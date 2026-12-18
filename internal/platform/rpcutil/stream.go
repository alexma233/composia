package rpcutil

import "context"

// Receive keeps the only stream writer free to handle local events between frames.
// The caller owns the transport and must close it to interrupt a blocked read.
func Receive[T any](ctx context.Context, receive func() (*T, error)) (<-chan *T, <-chan error) {
	frames := make(chan *T)
	done := make(chan error, 1)
	go func() {
		for {
			frame, err := receive()
			if err != nil {
				done <- err
				return
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
				return
			}
		}
	}()
	return frames, done
}
