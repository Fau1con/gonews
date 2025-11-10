package app

import (
	"context"
	"fmt"
	"log/slog"
	"net/http"
	"newsservice/api"
	"newsservice/internal/infrastructure/config"
	"newsservice/internal/models"
	"newsservice/internal/rss"
	transport "newsservice/internal/transport/http"
	"newsservice/storage"
	"os"
	"strconv"
	"strings"
	"time"

	kfk "github.com/Fau1con/kafkawrapper"
)

// Run запускает приложение Newsservice
func Run() error {
	ctxmain := context.Background()

	cfg, err := config.LoadConfig("configs/dev.yaml")
	if err != nil {
		return fmt.Errorf("failed to loag config: %w", err)
	}

	ctxMain, cancel := context.WithCancel(context.Background())
	defer cancel()

	level := slog.LevelInfo
	switch strings.ToLower(cfg.Logging.Level) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	log := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))

	// Подключение к новостной БД
	pool, err := storage.NewStorage(*cfg, log)
	if err != nil {
		log.Error("Error DB connection", "error", err)
		return err
	}
	defer pool.Close()

	apiInstance := api.NewApi(ctxMain, http.NewServeMux(), pool, log)

	// Инициализация Kafka клиентов
	kafkaBrokers := cfg.Kafka.Brokers
	if len(kafkaBrokers) == 0 {
		kafkaBrokers = []string{"kafka:9093"}
	}
	consumer, err := kfk.NewConsumer(kafkaBrokers, "news_input")
	if err != nil {
		log.Error("Kafka consumer creating error",
			slog.Any("%v\n", err))
		return err
	}
	producer, err := kfk.NewProducer(kafkaBrokers)
	log.Info("Producer created! Broker: ",
		slog.Any("%v", kafkaBrokers))
	if err != nil {
		log.Error("Kafka creating producer error",
			slog.Any("%v\n", err))
		return err
	}

	// Каналы для обработки новостей
	newsStream := make(chan []models.NewsFullDetailed)
	errorStream := make(chan error)

	// Запуск парсеров RSS
	for _, source := range cfg.App.FeedURLs {
		go asynParser(source.URL, newsStream, errorStream, int(cfg.GetAppProcesingInterval()))
	}

	// Горутина для добавления новостей в БД
	go func() {
		for new := range newsStream {
			pool.AddNews(ctxMain, new)
		}
	}()

	// Горутина для обработки ошибок
	go func() {
		for err := range errorStream {
			log.Error("news parsing error", "error", err)
		}
	}()

	// Горутина для обработки Kafka сообщений
	go func() {
		for {
			log.Info("Start getting message and redirecting")
			msg, err := consumer.GetMessages(ctxmain)
			if err != nil {
				log.Error("failed to read message from Kafka",
					slog.Any("%v\n", err))
				continue
			}

			path := string(msg.Value)
			log.Info("Received Kafka message", "path", path)

			// Обрабатываем запрос напрямую через внутренний API
			data, err := processRequest(ctxmain, path, apiInstance, log)
			if err != nil {
				log.Error("failed to process request",
					slog.Any("path", path),
					slog.Any("error", err))
				continue
			}

			// Маршрутизация по типам запросов
			if strings.Contains(path, "/newsdetail") {
				err := producer.SendMessage(ctxMain, cfg.Kafka.Topics.NewsDetail, data)
				if err != nil {
					log.Error("failed to write message to Kafka",
						slog.Any("%v\n", err))
					continue
				}
			} else if strings.Contains(path, "/newslist/filtered/") {
				err := producer.SendMessage(ctxmain, cfg.Kafka.Topics.FilteredContent, data)
				if err != nil {
					log.Error("Failed to write message to Kafka",
						slog.Any("%v\n", err))
					continue
				}
			} else if strings.Contains(path, "/newslist/") {
				err := producer.SendMessage(ctxmain, cfg.Kafka.Topics.NewsList, data)
				if err != nil {
					log.Error("failed to write message to Kafka",
						slog.Any("%v\n", err))
					continue
				}
			}
		}
	}()

	// Настройка роутера и middleware
	var handler http.Handler = apiInstance.Router()
	handler = transport.CORSMiddleware()(handler)
	handler = transport.RequestIDMiddleware(handler)
	handler = transport.LoggingMiddleware(log)(handler)

	log.Info("Server newsservice APP start working at port",
		slog.Any("%v\n", cfg.HTTP.Port))
	return http.ListenAndServe(":"+strconv.Itoa(cfg.HTTP.Port), handler)
}

// asynParser асинхронно обрабатывает RSS-ленты
func asynParser(source string, news chan<- []models.NewsFullDetailed, errs chan<- error, interval int) {
	for {
		rssnews, err := rss.Parse(source)
		if err != nil {
			errs <- err
			continue
		}
		news <- rssnews
		time.Sleep(time.Duration(interval) * time.Minute)
	}
}

// processRequest обрабатывает запрос напрямую через внутренний API
func processRequest(ctx context.Context, path string, apiInstance *api.Api, log *slog.Logger) ([]byte, error) {
	if path == "" {
		return nil, fmt.Errorf("path cannot be empty")
	}

	// Создаём фиктивный HTTP запрос для внутренней обработки
	req, err := http.NewRequest(http.MethodGet, path, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}
	req = req.WithContext(ctx)

	// Используем ResponseRecorder для захвата ответа
	rr := &responseRecorder{
		statusCode: 200,
		body:       &strings.Builder{},
		headers:    make(http.Header),
	}

	// Вызываем обработчик напрямую
	apiInstance.Router().ServeHTTP(rr, req)

	if rr.statusCode != http.StatusOK {
		return nil, fmt.Errorf("handler returned status %d", rr.statusCode)
	}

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
