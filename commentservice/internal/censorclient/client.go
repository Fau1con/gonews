package censorclient

import (
	"context"
	"fmt"
	"os"
	"time"

	v1 "github.com/GoNewsProject/protonews/censor/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
)

type Client interface {
	Check(ctx context.Context, text string) (bool, string, error)
}

type grpcClient struct {
	cc     *grpc.ClientConn
	client v1.CensorServiceClient
}

func New(addr string) (Client, error) {
	if addr == "" {
		if v := os.Getenv("CENSOR_GRPC_ADDR"); v != "" {
			addr = v
		} else {
			addr = "censorservice:50051"
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := grpc.DialContext(ctx, addr, grpc.WithTransportCredentials(insecure.NewCredentials()), grpc.WithBlock())
	if err != nil {
		return nil, fmt.Errorf("failed to dial censor grpc: %w", err)
	}
	return &grpcClient{cc: conn, client: v1.NewCensorServiceClient(conn)}, nil
}

func (c *grpcClient) Check(ctx context.Context, text string) (bool, string, error) {
	resp, err := c.client.CheckComment(ctx, &v1.CheckCommentRequest{Text: text})
	if err != nil {
		return false, "", err
	}
	return resp.GetApproved(), resp.GetReason(), nil
}

func (c *grpcClient) Close() error { return c.cc.Close() }
