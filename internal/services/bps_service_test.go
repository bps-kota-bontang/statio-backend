package services

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestGetUserInfoUsesGerbangRequestAndParsesData(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Helper()
		if r.Method != http.MethodPost {
			t.Errorf("request method = %q, want POST", r.Method)
		}
		if r.Header.Get("User-Agent") == "" {
			t.Error("request is missing browser User-Agent")
		}
		if got := r.Header.Get("Content-Type"); got != "application/json" {
			t.Errorf("Content-Type = %q, want application/json", got)
		}

		var payload map[string]string
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Errorf("decode request body: %v", err)
		}
		if payload["code"] != "test-code" || payload["type"] != "accounts" || payload["realm"] != "pegawai" {
			t.Errorf("request payload = %#v, want code/type/realm values", payload)
		}

		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"sub":"subject-1","email":"user@example.com","name":"Test User"}}`))
	}))
	defer server.Close()

	service := &BPSService{
		endpoint: server.URL,
		client:   &http.Client{Timeout: time.Second},
	}
	user, err := service.GetUserInfo("test-code", "pegawai", "accounts")
	if err != nil {
		t.Fatalf("GetUserInfo() error = %v", err)
	}
	if user.Email != "user@example.com" || user.Name != "Test User" || user.Sub != "subject-1" {
		t.Errorf("GetUserInfo() = %#v, want parsed Gerbang BPS data", user)
	}
}

func TestGetUserInfoReturnsGerbangErrorDetails(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"message":"code expired"}`))
	}))
	defer server.Close()

	service := &BPSService{endpoint: server.URL, client: server.Client()}
	_, err := service.GetUserInfo("expired-code", "pegawai", "accounts")
	if err == nil {
		t.Fatal("GetUserInfo() error = nil, want upstream error")
	}
	if !strings.Contains(err.Error(), "HTTP 401: code expired") {
		t.Errorf("GetUserInfo() error = %q, want status and Gerbang message", err)
	}
}
