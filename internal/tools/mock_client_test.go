package tools

import (
	"context"
	"net/url"
)

type mockClient struct {
	getFunc  func(ctx context.Context, path string, params url.Values) ([]byte, error)
	postFunc func(ctx context.Context, path string, body any) ([]byte, error)
}

func (m *mockClient) Get(ctx context.Context, path string, params url.Values) ([]byte, error) {
	if m.getFunc != nil {
		return m.getFunc(ctx, path, params)
	}
	return nil, nil
}

func (m *mockClient) Post(ctx context.Context, path string, body any) ([]byte, error) {
	if m.postFunc != nil {
		return m.postFunc(ctx, path, body)
	}
	return nil, nil
}
