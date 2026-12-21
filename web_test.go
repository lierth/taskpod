//go:build web

package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestWebAuthAndAPICall(t *testing.T) {
	svc, err := newTaskServiceWithDir(t.TempDir())
	if err != nil {
		t.Fatalf("init service: %v", err)
	}
	defer svc.Shutdown()

	auth := newWebAuth("test-password")
	mux := http.NewServeMux()
	mux.HandleFunc("/api/session", auth.handleSession)
	mux.HandleFunc("/api/login", auth.handleLogin)
	mux.HandleFunc("/api/logout", auth.handleLogout)
	mux.HandleFunc("/api/call", auth.requireAuth(handleAPICall(svc)))
	srv := httptest.NewServer(mux)
	defer srv.Close()

	post := func(path, body, cookie string, headers map[string]string) (int, string, *http.Response) {
		t.Helper()
		req, err := http.NewRequest(http.MethodPost, srv.URL+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		if cookie != "" {
			req.Header.Set("Cookie", cookie)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(data), resp
	}

	if status, _, _ := post("/api/call", `{"method":"TaskService.GetSettings","args":[]}`, "", map[string]string{"X-TaskPod-Request": "1"}); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 before login, got %d", status)
	}
	if status, _, _ := post("/api/login", `{"password":"wrong"}`, "", map[string]string{"X-TaskPod-Request": "1"}); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 for wrong password, got %d", status)
	}
	status, body, resp := post("/api/login", `{"password":"test-password"}`, "", map[string]string{"X-TaskPod-Request": "1"})
	if status != http.StatusOK {
		t.Fatalf("login failed: %d %s", status, body)
	}
	cookies := resp.Cookies()
	if len(cookies) == 0 || cookies[0].Name != sessionCookieName || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", cookies)
	}
	cookie := cookies[0].Name + "=" + cookies[0].Value

	status, body, _ = post("/api/call", `{"method":"TaskService.GetSettings","args":[]}`, cookie, nil)
	if status != http.StatusForbidden {
		t.Fatalf("expected 403 without request marker, got %d %s", status, body)
	}
	status, body, _ = post("/api/call", `{"method":"TaskService.GetSettings","args":[]}`, cookie, map[string]string{"X-TaskPod-Request": "1"})
	if status != http.StatusOK {
		t.Fatalf("authorized call failed: %d %s", status, body)
	}
	var parsed struct {
		Result struct {
			Theme string `json:"theme"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(body), &parsed); err != nil || parsed.Result.Theme == "" {
		t.Fatalf("unexpected settings response: %s err=%v", body, err)
	}
	status, body, _ = post("/api/call", `{"method":"TaskService.GetTask","args":["missing"]}`, cookie, map[string]string{"X-TaskPod-Request": "1"})
	if status != http.StatusBadRequest || !bytes.Contains([]byte(body), []byte("任务不存在")) {
		t.Fatalf("expected service error, got %d %s", status, body)
	}
	status, _, _ = post("/api/logout", "", cookie, map[string]string{"X-TaskPod-Request": "1"})
	if status != http.StatusOK {
		t.Fatalf("logout failed: %d", status)
	}
	if status, _, _ := post("/api/call", `{"method":"TaskService.GetSettings","args":[]}`, cookie, map[string]string{"X-TaskPod-Request": "1"}); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", status)
	}
}
