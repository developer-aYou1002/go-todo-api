package main

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireAPIToken(t *testing.T) {
	const token = "test-only-token"
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	handler := requireAPIToken(next, token)

	tests := []struct {
		name   string
		path   string
		auth   string
		status int
	}{
		{"健康检查无需令牌", "/healthz", "", http.StatusOK},
		{"待办接口缺少令牌", "/todos", "", http.StatusUnauthorized},
		{"待办接口令牌错误", "/todos", "Bearer wrong", http.StatusUnauthorized},
		{"待办接口令牌正确", "/todos", "Bearer " + token, http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.auth != "" {
				req.Header.Set("Authorization", tt.auth)
			}
			recorder := httptest.NewRecorder()

			handler.ServeHTTP(recorder, req)

			if recorder.Code != tt.status {
				t.Errorf("状态码为 %d，期望 %d", recorder.Code, tt.status)
			}
		})
	}
}
