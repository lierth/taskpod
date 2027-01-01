//go:build web

package main

import (
	"bufio"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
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
	mux.HandleFunc("/api/events", auth.requireAuth(handleEvents(svc)))
	srv := httptest.NewServer(gzipMiddleware(mux))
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
	// Verify gzip compression on API call and GetDashboard single roundtrip.
	gzReq, err := http.NewRequest(http.MethodPost, srv.URL+"/api/call", strings.NewReader(`{"method":"TaskService.GetDashboard","args":[]}`))
	if err != nil {
		t.Fatal(err)
	}
	gzReq.Header.Set("Content-Type", "application/json")
	gzReq.Header.Set("X-TaskPod-Request", "1")
	gzReq.Header.Set("Accept-Encoding", "gzip")
	gzReq.Header.Set("Cookie", cookie)
	gzClient := &http.Client{Transport: &http.Transport{DisableCompression: true}}
	gzResp, err := gzClient.Do(gzReq)
	if err != nil {
		t.Fatal(err)
	}
	if gzResp.Header.Get("Content-Encoding") != "gzip" {
		t.Fatalf("expected gzip Content-Encoding, got %q", gzResp.Header.Get("Content-Encoding"))
	}
	zr, err := gzip.NewReader(gzResp.Body)
	if err != nil {
		t.Fatal(err)
	}
	gzBody, _ := io.ReadAll(zr)
	_ = zr.Close()
	_ = gzResp.Body.Close()
	if !bytes.Contains(gzBody, []byte(`"revision"`)) {
		t.Fatalf("expected dashboard snapshot in gzipped body, got %s", gzBody)
	}

	// Verify SSE /api/events receives initial revision and pushes on state change.
	sseReq, err := http.NewRequest(http.MethodGet, srv.URL+"/api/events", nil)
	if err != nil {
		t.Fatal(err)
	}
	sseReq.Header.Set("Cookie", cookie)
	sseResp, err := srv.Client().Do(sseReq)
	if err != nil {
		t.Fatal(err)
	}
	defer sseResp.Body.Close()
	if !strings.HasPrefix(sseResp.Header.Get("Content-Type"), "text/event-stream") {
		t.Fatalf("expected text/event-stream, got %q", sseResp.Header.Get("Content-Type"))
	}
	lineCh := make(chan string, 4)
	go func() {
		sc := bufio.NewScanner(sseResp.Body)
		for sc.Scan() {
			if strings.HasPrefix(sc.Text(), "data: ") {
				lineCh <- sc.Text()
			}
		}
	}()
	select {
	case first := <-lineCh:
		if first == "" {
			t.Fatal("empty initial SSE event")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for initial SSE event")
	}
	if _, err := svc.CreateTask(CreateTaskInput{
		Name:          "SSE Task",
		Runtime:       RuntimeShell,
		ScriptContent: "#!/bin/sh\necho sse\n",
		ScheduleKind:  "manual",
	}); err != nil {
		t.Fatal(err)
	}
	select {
	case next := <-lineCh:
		if !strings.HasPrefix(next, "data: ") {
			t.Fatalf("unexpected SSE update: %q", next)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for pushed SSE update")
	}

	status, _, _ = post("/api/logout", "", cookie, map[string]string{"X-TaskPod-Request": "1"})
	if status != http.StatusOK {
		t.Fatalf("logout failed: %d", status)
	}
	if status, _, _ := post("/api/call", `{"method":"TaskService.GetSettings","args":[]}`, cookie, map[string]string{"X-TaskPod-Request": "1"}); status != http.StatusUnauthorized {
		t.Fatalf("expected 401 after logout, got %d", status)
	}
}
