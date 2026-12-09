package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Todo struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
	Done  bool   `json:"done"`
}

func main() {
	db, err := openDB()
	if err != nil {
		log.Fatalf("连接数据库失败：%v", err)
	}
	defer db.Close()

	token := os.Getenv("TODO_API_TOKEN")
	if token == "" {
		log.Fatal("请设置 TODO_API_TOKEN")
	}

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	log.Printf("服务监听端口 %s", port)
	log.Fatal(http.ListenAndServe(":"+port, newHandler(db, token)))
}

func openDB() (*pgxpool.Pool, error) {
	databaseURL := os.Getenv("DATABASE_URL")
	if databaseURL == "" {
		return nil, fmt.Errorf("请设置 DATABASE_URL")
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	db, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		return nil, err
	}
	if err := db.Ping(ctx); err != nil {
		db.Close()
		return nil, err
	}

	return db, nil
}

func listTodos(ctx context.Context, db *pgxpool.Pool) ([]Todo, error) {
	rows, err := db.Query(ctx, `SELECT id, title, done FROM todos ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	todos := make([]Todo, 0)
	for rows.Next() {
		var todo Todo
		if err := rows.Scan(&todo.ID, &todo.Title, &todo.Done); err != nil {
			return nil, err
		}
		todos = append(todos, todo)
	}

	return todos, rows.Err()
}

func readTodoID(w http.ResponseWriter, r *http.Request) (int64, bool) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || id <= 0 {
		http.Error(w, "待办 ID 必须是正整数", http.StatusBadRequest)
		return 0, false
	}

	return id, true
}

func completeTodo(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool) {
	id, ok := readTodoID(w, r)
	if !ok {
		return
	}

	var todo Todo
	err := db.QueryRow(
		r.Context(),
		`UPDATE todos SET done = TRUE WHERE id = $1 RETURNING id, title, done`,
		id,
	).Scan(&todo.ID, &todo.Title, &todo.Done)

	if errors.Is(err, pgx.ErrNoRows) {
		http.Error(w, "待办事项不存在", http.StatusNotFound)
		return
	}
	if err != nil {
		log.Printf("完成待办事项失败：%v", err)
		http.Error(w, "完成待办事项失败", http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	if err := json.NewEncoder(w).Encode(todo); err != nil {
		log.Printf("输出待办事项失败：%v", err)
	}
}

func deleteTodo(w http.ResponseWriter, r *http.Request, db *pgxpool.Pool) {
	id, ok := readTodoID(w, r)
	if !ok {
		return
	}

	result, err := db.Exec(r.Context(), `DELETE FROM todos WHERE id = $1`, id)
	if err != nil {
		log.Printf("删除待办事项失败：%v", err)
		http.Error(w, "删除待办事项失败", http.StatusInternalServerError)
		return
	}
	if result.RowsAffected() == 0 {
		http.Error(w, "待办事项不存在", http.StatusNotFound)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func requireAPIToken(next http.Handler, token string) http.Handler {
	expected := []byte("Bearer " + token)

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		provided := []byte(r.Header.Get("Authorization"))
		if r.URL.Path != "/healthz" && subtle.ConstantTimeCompare(provided, expected) != 1 {
			w.Header().Set("WWW-Authenticate", "Bearer")
			http.Error(w, "请提供有效的访问令牌", http.StatusUnauthorized)
			return
		}

		next.ServeHTTP(w, r)
	})
}

func newHandler(db *pgxpool.Pool, token string) http.Handler {
	// 把 mux 的创建和全部路由注册移到这里。

	mux := http.NewServeMux()

	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.Write([]byte("go is running\n"))
	})

	mux.HandleFunc("GET /todos", func(w http.ResponseWriter, r *http.Request) {
		result, err := listTodos(r.Context(), db)
		if err != nil {
			log.Printf("查询待办事项失败：%v", err)
			http.Error(w, "查询待办事项失败", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		if err := json.NewEncoder(w).Encode(result); err != nil {
			log.Printf("输出待办事项失败：%v", err)
		}
	})
	mux.HandleFunc("POST /todos", func(w http.ResponseWriter, r *http.Request) {
		var input struct {
			Title string `json:"title"`
		}

		decoder := json.NewDecoder(r.Body)
		if err := decoder.Decode(&input); err != nil {
			http.Error(w, "请求体必须是有效的 JSON 对象", http.StatusBadRequest)
			return
		}
		if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
			http.Error(w, "请求体只能包含一个 JSON 对象", http.StatusBadRequest)
			return
		}

		title := strings.TrimSpace(input.Title)
		if title == "" {
			http.Error(w, "标题不能为空", http.StatusBadRequest)
			return
		}

		var todo Todo
		err := db.QueryRow(
			r.Context(),
			`INSERT INTO todos (title) VALUES ($1) RETURNING id, title, done`,
			title,
		).Scan(&todo.ID, &todo.Title, &todo.Done)
		if err != nil {
			log.Printf("保存待办事项失败：%v", err)
			http.Error(w, "保存待办事项失败", http.StatusInternalServerError)
			return
		}

		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusCreated)
		if err := json.NewEncoder(w).Encode(todo); err != nil {
			log.Printf("输出新待办事项失败：%v", err)
		}
	})

	mux.HandleFunc("PATCH /todos/{id}/done", func(w http.ResponseWriter, r *http.Request) {
		completeTodo(w, r, db)
	})

	mux.HandleFunc("DELETE /todos/{id}", func(w http.ResponseWriter, r *http.Request) {
		deleteTodo(w, r, db)
	})

	return logRequests(requireAPIToken(mux, token))
}
