package http

import (
	"apigateway/internal/models"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	httputils "github.com/Fau1con/renderresponse"

	kfk "github.com/Fau1con/kafkawrapper"
	"github.com/segmentio/kafka-go"
)

const DEFAULT_LIMIT = "10"
const PAGE = "1"

// decodeKafkaPayload декодирует base64 содержимое сообщений Kafka.
func decodeKafkaPayload(payload []byte) []byte {
	var obj map[string]interface{}
	if err := json.Unmarshal(payload, &obj); err == nil {
		if v, ok := obj["data"].(string); ok && v != "" {
			if decoded, err := base64.StdEncoding.DecodeString(v); err == nil {
				if json.Valid(decoded) {
					obj["data"] = json.RawMessage(decoded)
				} else {
					obj["data"] = string(decoded)
				}
				if out, err := json.Marshal(obj); err == nil {
					return out
				}
			}
		}
	}
	if decoded, err := base64.StdEncoding.DecodeString(string(payload)); err == nil && json.Valid(decoded) {
		return decoded
	}
	return payload
}

// normalizeKafkaData преобразует []byte в пригодный для JSON тип:
// - если внутри валидный JSON, возвращает распарсенный объект (map/array и т.д.)
// - иначе возвращает строку
func normalizeKafkaData(payload []byte) interface{} {
	decoded := decodeKafkaPayload(payload)
	var anyObj interface{}
	if err := json.Unmarshal(decoded, &anyObj); err == nil {
		return anyObj
	}
	return string(decoded)
}

func HandleRoot(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusOK)
	w.Write([]byte("GoNews Server"))
}

// HandleNewsList Враппер для хендлера
func HandleNewsList(ctx context.Context, c *kfk.Consumer, p *kfk.Producer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httputils.ValidateMethod(w, r, http.MethodGet, http.MethodOptions) {
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		pageStr := r.URL.Query().Get("page")
		if pageStr == "" {
			pageStr = PAGE
		}

		limitStr := r.URL.Query().Get("n")
		if limitStr == "" {
			limitStr = r.URL.Query().Get("limit")
			if limitStr == "" {
				limitStr = DEFAULT_LIMIT
			}
		}

		page, err := strconv.Atoi(pageStr)
		if err != nil {
			log.Println("Invalid page parameter, used default parameter")
		}

		limit, err := strconv.Atoi(limitStr)
		if err != nil {
			log.Println("Invalid limit parameter, used default parameter")
		}

		// по API newsservice требуются limit, offset, page
		// offset вычислим как (page-1)*limit
		offset := 0
		if page > 1 && limit > 0 {
			offset = (page - 1) * limit
		}
		kafkaMessage := fmt.Sprintf("/newslist/?limit=%d&offset=%d&page=%d", limit, offset, page)

		err = p.SendMessage(ctx, "news_input", []byte(kafkaMessage))
		if err != nil {
			httputils.RenderError(w, "Failed to write message in Kafka", http.StatusInternalServerError)
			return
		}

		msg, err := c.GetMessages(ctx)
		if err != nil {
			httputils.RenderError(w, "Failed to read message from Kafka", http.StatusInternalServerError)
			return
		}

		httputils.RenderJSON(w, normalizeKafkaData(msg.Value), http.StatusOK)
	}
}

// HandleFilterContent Враппер для хендлера
func HandleFilterContent(ctx context.Context, c *kfk.Consumer, p *kfk.Producer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httputils.ValidateMethod(w, r, http.MethodGet, http.MethodOptions) {
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		// Собираем все возможные параметры фильтрации
		query := r.URL.Query()
		category := query.Get("category")
		author := query.Get("author")
		date := query.Get("date")
		tags := query.Get("tags")
		limit := query.Get("limit")

		var queryParams []string

		if category != "" {
			queryParams = append(queryParams, "category="+category)
		}
		if author != "" {
			queryParams = append(queryParams, "author="+author)
		}
		if date != "" {
			queryParams = append(queryParams, "date="+date)
		}
		if tags != "" {
			queryParams = append(queryParams, "tags="+tags)
		}
		if limit != "" {
			queryParams = append(queryParams, "limit="+limit)
		} else {
			queryParams = append(queryParams, "limit="+DEFAULT_LIMIT)
		}

		kafkaMessage := "newslist/filtered"
		if len(queryParams) > 0 {
			kafkaMessage += "?" + strings.Join(queryParams, "&")
		}

		err := p.SendMessage(ctx, "news_input", []byte(kafkaMessage))
		if err != nil {
			httputils.RenderError(w, "Failed to write message in Kafka", http.StatusInternalServerError)
		}

		msg, err := c.GetMessages(ctx)
		if err != nil {
			httputils.RenderError(w, "Failed to read message in Kafka", http.StatusInternalServerError)
		}

		httputils.RenderJSON(w, normalizeKafkaData(msg.Value), http.StatusOK)
	}
}

// HandleFilterDate Враппер для хендлера
func HandleFilterDate(ctx context.Context, c *kfk.Consumer, p *kfk.Producer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httputils.ValidateMethod(w, r, http.MethodGet, http.MethodOptions) {
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		date := r.URL.Query().Get("date")
		if date == "" {
			httputils.RenderError(w, "Invalid date parameter", http.StatusBadRequest)
		}

		err := p.SendMessage(ctx, "news_input", []byte("newslist/filtered/?date="+date))
		if err != nil {
			httputils.RenderError(w, "Failed to write message in Kafka", http.StatusInternalServerError)
		}

		msg, err := c.GetMessages(ctx)
		if err != nil {
			httputils.RenderError(w, "Failed to read message in Kafka", http.StatusInternalServerError)
		}

		httputils.RenderJSON(w, normalizeKafkaData(msg.Value), http.StatusOK)
	}
}

// HandleNewsDetail Враппер для хендлера
func HandleNewsDetail(ctx context.Context, detailConsumer, commentConsumer *kfk.Consumer, newsProducer, commentProducer *kfk.Producer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httputils.ValidateMethod(w, r, http.MethodGet, http.MethodOptions) {
			return
		}

		newsID := r.URL.Query().Get("id")
		if newsID == "" {
			httputils.RenderError(w, "Invalid id parameter", http.StatusBadRequest)
			return
		}

		chData := make(chan models.DetailedResponse, 2)

		var wg sync.WaitGroup
		wg.Add(2)

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		// Получение информации по новости
		go func() {
			defer wg.Done()
			if err := detailedNewsRedirectHandler(ctx, newsID, detailConsumer, newsProducer, chData); err != nil {
				select {
				case chData <- models.DetailedResponse{Error: err}:
				default:
				}
			}
		}()

		// Получение комментариев
		go func() {
			defer wg.Done()
			if err := commentsListRedirectHandler(ctx, newsID, commentConsumer, commentProducer, chData); err != nil {
				select {
				case chData <- models.DetailedResponse{Error: err}:
				default:
				}
			}
		}()
		wg.Wait()
		close(chData)

		finalResponse, err := combineResponses(chData)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		httputils.RenderJSON(w, finalResponse, http.StatusOK)
	}
}

func detailedNewsRedirectHandler(ctx context.Context, newsID string, detailConsumer *kfk.Consumer, p *kfk.Producer, chData chan<- models.DetailedResponse) error {
	// newsservice ожидает формат /newsdetail/?newsID=
	err := p.SendMessage(ctx, "news_input", []byte("/newsdetail/?newsID="+newsID))
	if err != nil {
		return fmt.Errorf("failed to write message in Kafka: %w", err)
	}
	msg, err := detailConsumer.GetMessages(ctx)
	if err != nil {
		return fmt.Errorf("error when reading message from Kafka: %w", err)
	}
	decoded := decodeKafkaPayload(msg.Value)
	newsData := models.DetailedResponse{Data: string(decoded)}
	chData <- newsData
	return nil
}

func commentsListRedirectHandler(ctx context.Context, newsID string, c *kfk.Consumer, p *kfk.Producer, chData chan<- models.DetailedResponse) error {
	// commentservice ожидает формат /comments/?newsID=
	err := p.SendMessage(ctx, "comments_input", []byte("/comments/?newsID="+newsID))
	if err != nil {
		return fmt.Errorf("failed to write message in Kafka: %w", err)
	}
	msg, err := c.GetMessages(ctx)
	if err != nil {
		return fmt.Errorf("failed to read message from Kafka: %w", err)
	}
	decoded := decodeKafkaPayload(msg.Value)
	commentsData := models.DetailedResponse{Data: string(decoded)}
	chData <- commentsData
	return nil
}

// Функция распределения ответов от разных сервисов
func combineResponses(chData <-chan models.DetailedResponse) (models.FinalResponse, error) {
	var finalResponse models.FinalResponse
	for response := range chData {
		v, ok := response.Data.(string)
		if !ok {
			return models.FinalResponse{}, fmt.Errorf("unexpected response type not ok: %T", v)
		}
		if strings.Contains(v, "Title") {
			finalResponse.News = v
		}
		if strings.Contains(v, "comment") {
			finalResponse.Comments = v
		}
	}
	return finalResponse, nil
}

// HandleCommentsByNews Враппер для хендлера
func HandleCommentsByNews(ctx context.Context, c *kfk.Consumer, p *kfk.Producer) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httputils.ValidateMethod(w, r, http.MethodGet, http.MethodOptions) {
			return
		}
		newsID := r.URL.Query().Get("newsID")
		if newsID == "" {
			httputils.RenderError(w, "Invalid newsID parameter", http.StatusBadRequest)
		}
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		err := p.SendMessage(ctx, "comments_input", []byte("/comments/?newsID="+newsID))
		if err != nil {
			httputils.RenderError(w, "Failed to write message in Kafka", http.StatusInternalServerError)
		}

		msg, err := c.GetMessages(ctx)
		if err != nil {
			httputils.RenderError(w, "Failed to read message in Kafka", http.StatusInternalServerError)
		}

		httputils.RenderJSON(w, normalizeKafkaData(msg.Value), http.StatusOK)
	}
}

// HandleAddComment Враппер для хендлера
func HandleAddComment(ctx context.Context, c *kfk.Consumer, p *kfk.Producer, brokers []string, addCommentsTopic string, groupID string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !httputils.ValidateMethod(w, r, http.MethodPost, http.MethodOptions) {
			return
		}

		newsID := r.URL.Query().Get("news_id")
		if newsID == "" {
			newsID = r.URL.Query().Get("newsID")
		}
		if newsID == "" {
			newsID = r.URL.Query().Get("newsid")
		}
		if newsID == "" {
			httputils.RenderError(w, "Invalid news_id parameter", http.StatusBadRequest)
			return
		}

		var requestBody struct {
			Text string `json:"text"`
		}

		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			httputils.RenderError(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if requestBody.Text == "" {
			httputils.RenderError(w, "Invalid comment text", http.StatusBadRequest)
			return
		}

		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()

		url := fmt.Sprintf("/addComment/?newsID=%s&comment=%s", newsID, requestBody.Text)

		err := p.SendMessage(ctx, "comments_input", []byte(url))
		if err != nil {
			httputils.RenderError(w, "Failed to write message in Kafka", http.StatusInternalServerError)
			return
		}

		// Читаем ответ из топика через отдельную consumer group (api-gateway)
		reader := kafka.NewReader(kafka.ReaderConfig{
			Brokers:     brokers,
			GroupID:     groupID,
			Topic:       addCommentsTopic,
			MinBytes:    1,
			MaxBytes:    10e6,
			StartOffset: kafka.FirstOffset,
		})
		defer reader.Close()

		m, err := reader.ReadMessage(ctx)
		if err != nil {
			httputils.RenderError(w, "Failed to read message in Kafka", http.StatusInternalServerError)
			return
		}

		httputils.RenderJSON(w, normalizeKafkaData(m.Value), http.StatusCreated)
	}
}
