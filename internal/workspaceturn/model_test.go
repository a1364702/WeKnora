package workspaceturn

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/stretchr/testify/require"
)

func TestOpenAIModelRejectsUnusableResponses(t *testing.T) {
	for _, test := range []struct {
		name   string
		status int
		body   string
	}{
		{name: "provider error", status: http.StatusUnauthorized, body: "private provider diagnostic"},
		{name: "oversized", status: http.StatusOK, body: strings.Repeat("x", maxModelResponseBytes+1)},
		{name: "partial", status: http.StatusOK, body: `{"choices":[{"message":{"role":"assistant","content":"private provider diagnostic"},"finish_reason":"length"}]}`},
		{name: "wrong role", status: http.StatusOK, body: `{"choices":[{"message":{"role":"user","content":"private provider diagnostic"}}]}`},
	} {
		t.Run(test.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
				writer.WriteHeader(test.status)
				_, _ = io.WriteString(writer, test.body)
			}))
			t.Cleanup(server.Close)
			model, err := NewOpenAIModel(OpenAIConfig{BaseURL: server.URL, Model: "test"})
			require.NoError(t, err)
			_, err = model.Complete(t.Context(), []ModelMessage{{Role: "user", Content: "Hi"}}, nil)
			require.Error(t, err)
			require.NotContains(t, err.Error(), "private provider diagnostic")
			require.NotContains(t, err.Error(), server.URL)
		})
	}
}

func TestOpenAIModelDoesNotFollowRedirects(t *testing.T) {
	handled := make(chan struct{}, 1)
	destination := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		handled <- struct{}{}
	}))
	t.Cleanup(destination.Close)
	server := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Redirect(writer, request, destination.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(server.Close)
	model, err := NewOpenAIModel(OpenAIConfig{BaseURL: server.URL, Model: "test", APIKey: "local-secret"})
	require.NoError(t, err)
	_, err = model.Complete(t.Context(), []ModelMessage{{Role: "user", Content: "local prompt"}}, nil)
	require.Error(t, err)
	require.Empty(t, handled)
}

func TestOpenAIModelPropagatesCallerCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		cancel()
	}))
	t.Cleanup(server.Close)
	model, err := NewOpenAIModel(OpenAIConfig{BaseURL: server.URL, Model: "test"})
	require.NoError(t, err)
	_, err = model.Complete(ctx, []ModelMessage{{Role: "user", Content: "Hi"}}, nil)
	require.ErrorIs(t, err, context.Canceled)
}
