package server

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	v1 "github.com/GoNewsProject/protonews/censor/v1"

	"censorservice/internal/censor"
)

type Server struct {
	v1.UnimplementedCensorServiceServer
	engine *censor.Engine
	log    *slog.Logger
}

func New(engine *censor.Engine) *Server {
	return &Server{engine: engine}
}

func NewWithLogger(logger *slog.Logger, engine *censor.Engine) *Server {
	return &Server{engine: engine, log: logger}
}

// CheckComment gRPC-метод для проверки комментариев на наличие запрещенного контента. Использует движок цензурирования для анализа текста.
func (s *Server) CheckComment(_ context.Context, req *v1.CheckCommentRequest) (*v1.CheckCommentResponse, error) {
	approved, reason, filtered, matches := s.engine.Check(req.GetText())
	resp := &v1.CheckCommentResponse{
		Approved:        approved,
		Reason:          reason,
		FilteredComment: filtered,
		Details:         map[string]string{},
	}
	if len(matches) > 0 {
		resp.Details["matches"] = strings.Join(matches, ",")
		resp.Details["matches_count"] = fmt.Sprintf("%d", len(matches))
	}
	return resp, nil
}
