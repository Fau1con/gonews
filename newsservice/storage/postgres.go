package storage

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"newsservice/internal/infrastructure/config"
	"newsservice/internal/models"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Storage struct {
	db       *pgxpool.Pool
	log      *slog.Logger
	isClosed bool
	mutex    sync.RWMutex
}

func NewStorage(cfg config.Config, log *slog.Logger) (*Storage, error) {
	connStr := fmt.Sprintf(
		"postgres://%s:%s@%s:%s/%s?sslmode=%s",
		cfg.DB.UserName,
		cfg.DB.Password,
		cfg.DB.Host,
		cfg.DB.Port,
		cfg.DB.DBName,
		cfg.DB.SSLMode,
	)

	db, err := pgxpool.New(context.Background(), connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to create connection pool: %w", err)
	}

	if err := db.Ping(context.Background()); err != nil {
		return nil, fmt.Errorf("failed to ping database: %w", err)
	}

	log.Info("Database connettion established")
	return &Storage{
		db:  db,
		log: log,
	}, nil
}

// Метод для подсчета количества новостей для пагинации
func (s *Storage) GetNewsCount(ctx context.Context, filter models.NewsFilter) (int, error) {
	query := `SELECT COUNT(*) FROM news WHERE 1=1`
	args := []interface{}{}
	argPos := 1

	if filter.Category != "" {
		query += fmt.Sprintf(" AND category = $%d", argPos)
		args = append(args, filter.Category)
		argPos++
	}
	if filter.Author != "" {
		query += fmt.Sprintf(" AND author = $%d", argPos)
		args = append(args, filter.Author)
		argPos++
	}
	if !filter.Date.IsZero() {
		query += fmt.Sprintf(" AND DATE(publisher_at) = $%d", argPos)
		args = append(args, filter.Date.Format("2006-01-02"))
		argPos++
	}

	var count int
	err := s.db.QueryRow(ctx, query, args...).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count news: %w", err)
	}

	return count, nil
}

// Метод для выборки новостей из БД по newsID
func (s *Storage) GetDetailedNews(ctx context.Context, newsID int) (models.NewsFullDetailed, error) {
	query := `SELECT id, title, description, content, author, published_at, source, link FROM news WHERE id = $1;`
	rows := s.db.QueryRow(ctx, query, newsID)

	post := models.NewsFullDetailed{}
	err := rows.Scan(
		&post.NewsID,
		&post.Title,
		&post.Description,
		&post.Author,
		&post.PublishedAt,
		&post.Source,
		&post.Link,
	)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			s.log.Warn("News not found", "newsID", newsID)
			return models.NewsFullDetailed{}, fmt.Errorf("news with ID %d not found", newsID)
		}

		s.log.Error(
			"Failed to get detailed news from database",
			slog.Any("error", err),
			slog.Int("newsID", newsID),
		)
		return models.NewsFullDetailed{}, fmt.Errorf("unable scan row: %w", err)
	}

	return post, nil
}

// Метод для выборки новостей из БД с фильтрацией и пагинацией
func (s *Storage) GetFilteredNews(ctx context.Context, filter models.NewsFilter) ([]models.NewsFullDetailed, error) {
	query := `
    SELECT
    id,
    title,
    description,
    content,
    author,
    published_at,
    source,
    link
    FROM news
    WHERE 1=1
	`

	args := []interface{}{}
	argPos := 1

	if filter.Author != "" {
		query += fmt.Sprintf(" AND author = $%d", argPos)
		args = append(args, filter.Author)
		argPos++
	}
	if !filter.Date.IsZero() {
		query += fmt.Sprintf(" AND DATE(published_at) = $%d", argPos)
		args = append(args, filter.Date.Format("2006-01-02"))
		argPos++
	}
	if filter.OrderBy != "" {
		query += " ORDER BY " + filter.OrderBy
	} else {
		query += " ORDER BY published_at DESC"
	}
	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT $%d", argPos)
		args = append(args, filter.Limit)
		argPos++
	}
	if filter.Offset > 0 {
		query += fmt.Sprintf(" OFFSET $%d", argPos)
		args = append(args, filter.Offset)
	}

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query news: %w", err)
	}
	defer rows.Close()

	var news []models.NewsFullDetailed
	for rows.Next() {
		var item models.NewsFullDetailed

		err := rows.Scan(
			&item.NewsID,
			&item.Title,
			&item.Description,
			&item.Content,
			&item.Author,
			&item.PublishedAt,
			&item.Source,
			&item.Link,
		)

		if err != nil {
			return nil, fmt.Errorf("failed to scan news row: %w", err)
		}

		news = append(news, item)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("rows iteration error: %w", err)
	}

	return news, nil
}

func (s *Storage) Close() {
	s.mutex.Lock()
	defer s.mutex.Unlock()

	if s.isClosed {
		s.log.Debug("Storage already closed")
		return
	}

	if s.db != nil {
		s.db.Close()
		s.db = nil
		s.log.Info("Database connection pool closed successfully")
	}

	s.isClosed = true
}

func (s *Storage) GetNewsList(ctx context.Context, filter models.NewsFilter) ([]models.NewsFullDetailed, error) {
	query := `
	SELECT
    id,
	title,
	description,
	content,
	author,
	published_at,
    source,
    link
	FROM news
	WHERE 1=1
	`
	args := []interface{}{}
	argPos := 1

	if filter.OrderBy != "" {
		query += " ORDER BY " + filter.OrderBy
	} else {
		query += " ORDER BY published_at DESC"
	}

	if filter.Limit > 0 {
		query += fmt.Sprintf(" LIMIT $%d", argPos)
		args = append(args, filter.Limit)
		argPos++
	}

	if filter.Offset > 0 {
		query += fmt.Sprintf(" OFFSET $%d", argPos)
		args = append(args, filter.Offset)
		argPos++
	}

	rows, err := s.db.Query(ctx, query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query news: %w", err)
	}
	defer rows.Close()

	var newsList []models.NewsFullDetailed
	for rows.Next() {
		var news models.NewsFullDetailed
		err := rows.Scan(
			&news.NewsID,
			&news.Title,
			&news.Description,
			&news.Content,
			&news.Author,
			&news.PublishedAt,
			&news.Source,
			&news.Link,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan news: %w", err)
		}
		newsList = append(newsList, news)
	}

	return newsList, nil
}

func (s *Storage) AddNews(ctx context.Context, news []models.NewsFullDetailed) (int, error) {
	if len(news) == 0 {
		return 0, nil
	}
	tx, err := s.db.Begin(ctx)
	if err != nil {
		s.log.Error("failed to start transaction", "error", err)
		return 0, fmt.Errorf("failed to start transaction: %w", err)
	}

	defer func() {
		if p := recover(); p != nil {
			_ = tx.Rollback(ctx)
			panic(p)
		} else if err != nil {
			if rollbackErr := tx.Rollback(ctx); rollbackErr != nil {
				s.log.Error("failed to rollback transaction", "error", rollbackErr)
				return
			}
		}
	}()

	batch := &pgx.Batch{}
	query := `
	INSERT INTO news(
	title, description, content, author, published_at, source, link)
	VALUES($1, $2, $3, $4, $5, $6, $7) ON CONFLICT (link) DO NOTHING
	`

	savedCount := 0
	for _, item := range news {
		content := item.Description

		batch.Queue(
			query,
			item.Title,
			item.Description,
			content,
			item.Author,
			item.PublishedAt,
			item.Source,
			item.Link,
		)
		savedCount++
	}

	batchResult := tx.SendBatch(ctx, batch)
	if err := batchResult.Close(); err != nil {
		s.log.Error("Failed to execute batch", "error", err)
		return 0, fmt.Errorf("failed to execute batch: %w", err)
	}

	if err := tx.Commit(ctx); err != nil {
		s.log.Error("Failed to commit transaction", "error", err)
		return 0, fmt.Errorf("failed to commit transaction: %w", err)
	}

	s.log.Debug("News saved successfully",
		slog.Int("items_saved", savedCount),
	)

	return savedCount, nil
}

func (s *Storage) NewsExists(ctx context.Context, newsID int) (bool, error) {
	if newsID <= 0 {
		return false, fmt.Errorf("news ID invalid parameter")
	}

	query := `
	SELECT EXISTS(
	SELECT 1 FROM news
	WHERE id = $1
	)
	`
	var exists bool
	err := s.db.QueryRow(ctx, query, newsID).Scan(&exists)
	if err != nil {
		s.log.Error("failed to check news existance in database", "error", err, "newsID", newsID)
		return false, fmt.Errorf("failed to check news existence: %w", err)
	}

	s.log.Debug("news existence checked", "news_id", newsID, "exists", exists)
	return exists, nil

}
