package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestCreateTodoInPostgres(t *testing.T) {
	if os.Getenv("RUN_DB_INTEGRATION") != "1" {
		t.Skip("设置 RUN_DB_INTEGRATION=1 后执行数据库集成测试")
	}

	const dsn = "postgres://postgres:todo_test_only@127.0.0.1:55432/todo_test?sslmode=disable"
	const token = "integration-test-token"
	const title = "集成测试待办"

	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()

	db, err := pgxpool.New(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(db.Close)

	handler := newHandler(db, token)
	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/todos",
		strings.NewReader(`{"title":"`+title+`"}`))
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("Content-Type", "application/json")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, req)

	if recorder.Code != http.StatusCreated {
		t.Fatalf("POST 状态码为 %d，期望 201，响应：%s", recorder.Code, recorder.Body.String())
	}

	var created Todo
	if err := json.Unmarshal(recorder.Body.Bytes(), &created); err != nil {
		t.Fatalf("无法解析响应：%v", err)
	}

	var stored Todo
	err = db.QueryRow(ctx, "SELECT id, title, done FROM public.todos WHERE id = $1", created.ID).
		Scan(&stored.ID, &stored.Title, &stored.Done)
	if err != nil {
		t.Fatalf("无法查到刚写入的待办：%v", err)
	}
	if created.ID <= 0 || stored.Title != title || stored.Done || stored != created {
		t.Fatalf("预期标题为 %q 且未完成，响应=%+v，数据库=%+v", title, created, stored)
	}
}
