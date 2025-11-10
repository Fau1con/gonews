package app

import (
	"commentservice/internal/api"
	"commentservice/internal/censorclient"
	"commentservice/internal/infrastructure/config"
	"commentservice/internal/service"
	transport "commentservice/internal/transport/http"
	"commentservice/storage"
	"context"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strconv"
	"strings"

	kfk "github.com/Fau1con/kafkawrapper"
	"github.com/gorilla/mux"
)

// Run запускает Commentservice приложение
func Run() error {
	ctxMain, cancel := context.WithCancel(context.Background())
	defer cancel()

	cfg, err := config.LoadConfig("configs/dev.yaml")
	if err != nil {
		log.Println("failed to load config from config file")
		return fmt.Errorf("failed to load config from config file: %w", err)
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))

	commentStorage, err := storage.NewCommentStorage(cfg, log)
	if err != nil {
		return fmt.Errorf("failed to connect to comments database: %w", err)
	}
	defer commentStorage.Close()

	newsStorage, err := storage.NewNewsStorage(cfg, log)
	if err != nil {
		return fmt.Errorf("failed to connect to news database: %w", err)
	}
	defer newsStorage.Close()

	censorAddr := cfg.GetCensorGRPCAddr()
	censor, err := censorclient.New(censorAddr)
	if err != nil {
		return fmt.Errorf("failed to init censor client: %w", err)
	}
	defer func() { _ = censor.(interface{ Close() error }).Close() }()

	commentService := service.NewCommentService(commentStorage, newsStorage, log, censor)

	apiInstance := api.NewApi(mux.NewRouter(), commentService)

	kafkaBrokers := cfg.Kafka.Brokers
	if len(kafkaBrokers) == 0 {
		kafkaBrokers = []string{"kafka:9093"}
	}
	consumer, err := kfk.NewConsumer(kafkaBrokers, cfg.Kafka.Topics.CommentInput)
	if err != nil {
		log.Error("failed to create Kafka consumer: ",
			slog.Any("%v\n", kafkaBrokers))
		return err
	}
	producer, err := kfk.NewProducer(kafkaBrokers)
	log.Info("producer created! Broker: ",
		slog.Any("%v\n", kafkaBrokers))
	if err != nil {
		log.Error("failed to create Kafka poducer",
			slog.Any("%v\n", err))
		return err
	}

	// Горутина для обработки Kafka сообщений
	go func() {
		for {
			log.Info("start getting message and redirecting")
			msg, err := consumer.GetMessages(ctxMain)
			if err != nil {
				log.Error("failed to read message from Kafka",
					slog.Any("%v\n", err))
				continue
			}

			path := string(msg.Value)
			if strings.TrimSpace(path) == "" {
				log.Error("failed to read data from Kafka message",
					slog.Any("error", fmt.Errorf("path is empty")))
				continue
			}

			log.Info("Received Kafka message", "path", path)

			// Обрабатываем запрос напрямую через внутренний API
			data, err := processRequest(ctxMain, path, apiInstance, log)
			if err != nil {
				log.Error("failed to process request",
					slog.Any("path", path),
					slog.Any("error", err))
			}

			// Отправляем ответ в Kafka даже при ошибке
			if len(data) > 0 {
				pathLower := strings.ToLower(path)
				if strings.Contains(pathLower, "/comments/?") {
					log.Info("Sending to comments topic", "topic", cfg.Kafka.Topics.Comments)
					err := producer.SendMessage(ctxMain, cfg.Kafka.Topics.Comments, data)
					if err != nil {
						log.Error("failed to write message to Kafka",
							slog.Any("%v\n", err))
						continue
					}
					log.Info("Message sent successfully to comments topic")
				} else if strings.Contains(pathLower, "/addcomment/?") {
					log.Info("Sending to add_comment topic", "topic", cfg.Kafka.Topics.AddComment)
					err := producer.SendMessage(ctxMain, cfg.Kafka.Topics.AddComment, data)
					if err != nil {
						log.Error("failed to write message to Kafka",
							slog.Any("%v\n", err))
						continue
					}
					log.Info("Message sent successfully to add_comment topic")
				} else {
					log.Warn("No matching topic for path", "path", path, "pathLower", pathLower)
				}
			}
		}
	}()

	var handler http.Handler = apiInstance.Router()
	handler = transport.CORSMiddleware()(handler)
	handler = transport.RequestIDMiddleware(handler)
	handler = transport.LoggingMiddleware(log)(handler)

	log.Info("server commentservice APP start working at port",
		slog.Any("%v\n", cfg.HTTP.Port))
	return http.ListenAndServe(":"+strconv.Itoa(cfg.HTTP.Port), handler)
}

// processRequest обрабатывает запрос напрямую через внутренний API
func processRequest(ctx context.Context, path string, apiInstance *api.Api, log *slog.Logger) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("path cannot be empty")
	}

	method := http.MethodGet
	if strings.Contains(strings.ToLower(path), "/addcomment/") {
		method = http.MethodPost
	}

	req, err := http.NewRequest(method, path, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req = req.WithContext(ctx)

	rr := &responseRecorder{
		statusCode: 200,
		body:       &strings.Builder{},
		headers:    make(http.Header),
	}

	apiInstance.Router().ServeHTTP(rr, req)

	// Возвращаем ответ независимо от статуса
	return []byte(rr.body.String()), nil
}

// responseRecorder реализует http.ResponseWriter для захвата ответа
type responseRecorder struct {
	statusCode int
	body       *strings.Builder
	headers    http.Header
}

func (rr *responseRecorder) Header() http.Header {
	return rr.headers
}

func (rr *responseRecorder) Write(data []byte) (int, error) {
	return rr.body.Write(data)
}

func (rr *responseRecorder) WriteHeader(statusCode int) {
	rr.statusCode = statusCode
}
