package app

import (
	"log"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"syscall"

	v1 "github.com/GoNewsProject/protonews/censor/v1"

	"google.golang.org/grpc"

	"censorservice/internal/censor"
	conf "censorservice/internal/infrastructure/config"
	"censorservice/internal/server"
)

// Run запускает gRPC сервер цензуры
func Run() error {
	cfg, err := conf.LoadConfig("configs/dev.yaml")
	if err != nil {
		return err
	}

	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{
		Level: slog.LevelDebug,
	}))

	addr := cfg.GetGRPCAddr()
	lis, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	logger.Info("censorservice gRPC listening", "addr", addr)

	eng := censor.NewEngine(cfg.GetBannedWords())
	s := grpc.NewServer()
	v1.RegisterCensorServiceServer(s, server.NewWithLogger(logger, eng))

	go func() {
		if err := s.Serve(lis); err != nil {
			log.Fatalf("serve failed: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	logger.Info("shutting down gRPC server")
	s.GracefulStop()
	return nil
}
