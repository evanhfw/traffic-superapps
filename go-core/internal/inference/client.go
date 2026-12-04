package inference

import (
	"context"
	"errors"
	"fmt"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "traffic/go-core/internal/inference/tritonpb"
)

const (
	modelName  = "yolo_prod"
	inputSide  = 640
	frameBytes = inputSide * inputSide * 3
	maxMsgSize = 16 << 20

	readyRetry   = 2 * time.Second
	readyMaxWait = 5 * time.Minute
)

// Client is the Triton gRPC client (spec §9.2.7).
type Client struct {
	conn *grpc.ClientConn
	api  pb.GRPCInferenceServiceClient
}

// NewClient creates a client for addr (host:port). It does not connect yet.
func NewClient(addr string) (*Client, error) {
	conn, err := grpc.NewClient(addr,
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithDefaultCallOptions(grpc.MaxCallRecvMsgSize(maxMsgSize), grpc.MaxCallSendMsgSize(maxMsgSize)))
	if err != nil {
		return nil, fmt.Errorf("inference: triton client: %w", err)
	}
	return &Client{conn: conn, api: pb.NewGRPCInferenceServiceClient(conn)}, nil
}

// Close closes the connection.
func (c *Client) Close() error { return c.conn.Close() }

// Ready returns nil if Triton is reachable and the model is ready (healthz, spec §9.2.2).
// The caller bounds it with ctx.
func (c *Client) Ready(ctx context.Context) error {
	resp, err := c.api.ModelReady(ctx, &pb.ModelReadyRequest{Name: modelName})
	if err != nil {
		return fmt.Errorf("inference: model ready: %w", err)
	}
	if !resp.GetReady() {
		return errors.New("inference: model " + modelName + " is not ready")
	}
	return nil
}

// WaitReady retries Ready every 2 s for at most 5 minutes (startup, spec §9.2.1).
func (c *Client) WaitReady(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, readyMaxWait)
	defer cancel()
	for {
		attempt, done := context.WithTimeout(ctx, readyRetry)
		err := c.Ready(attempt)
		done()
		if err == nil {
			return nil
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("inference: gave up waiting for triton: %w", errors.Join(ctx.Err(), err))
		case <-time.After(readyRetry):
		}
	}
}

// Infer sends n concatenated 640x640 rgb24 frames and returns RawOutputContents[0].
func (c *Client) Infer(ctx context.Context, input []byte, n int) ([]byte, error) {
	resp, err := c.api.ModelInfer(ctx, inferRequest(input, n))
	if err != nil {
		return nil, fmt.Errorf("inference: model infer: %w", err)
	}
	if len(resp.GetRawOutputContents()) == 0 {
		return nil, errors.New("inference: response has no raw output")
	}
	return resp.GetRawOutputContents()[0], nil
}

func inferRequest(input []byte, n int) *pb.ModelInferRequest {
	return &pb.ModelInferRequest{
		ModelName: modelName,
		Inputs: []*pb.ModelInferRequest_InferInputTensor{
			{Name: "images", Datatype: "UINT8", Shape: []int64{int64(n), inputSide, inputSide, 3}},
		},
		Outputs:          []*pb.ModelInferRequest_InferRequestedOutputTensor{{Name: "output0"}},
		RawInputContents: [][]byte{input},
	}
}
