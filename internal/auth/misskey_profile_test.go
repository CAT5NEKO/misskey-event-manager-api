package auth

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"miSchedule/internal/config"
)

func misskeyProfileTestConfig(serverURL string) *config.Config {
	return &config.Config{
		DevMode:        true,
		HostResolveMap: map[string]string{"misskey.example": serverURL},
	}
}

func TestMisskeyProfileClientFetchBio(t *testing.T) {
	var gotMethod, gotPath, gotAuth, gotContentType, gotBody string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotPath = r.URL.Path
		gotAuth = r.Header.Get("Authorization")
		gotContentType = r.Header.Get("Content-Type")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"description":"こんにちは\n😀"}`)
	}))
	defer server.Close()

	client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
	bio, err := client.FetchBio(context.Background(), "misskey.example", "secret-token")
	if err != nil {
		t.Fatalf("FetchBio: %v", err)
	}
	if bio != "こんにちは\n😀" {
		t.Errorf("bio = %q", bio)
	}
	if gotMethod != http.MethodPost || gotPath != "/api/i" {
		t.Errorf("request = %s %s", gotMethod, gotPath)
	}
	if gotAuth != "Bearer secret-token" {
		t.Errorf("Authorization = %q", gotAuth)
	}
	if gotContentType != "application/json" || gotBody != "{}" {
		t.Errorf("content-type=%q body=%q", gotContentType, gotBody)
	}
}

func TestMisskeyProfileClientDescriptionVariants(t *testing.T) {
	cases := []struct {
		name string
		body string
		want string
	}{
		{"empty", `{"description":""}`, ""},
		{"null", `{"description":null}`, ""},
		{"missing", `{}`, ""},
		{"number", `{"description":123}`, ""},
		{"object", `{"description":{"text":"x"}}`, ""},
		{"whitespace", `{"description":"  \n "}`, "  \n "},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				io.WriteString(w, tc.body)
			}))
			defer server.Close()
			client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
			bio, err := client.FetchBio(context.Background(), "misskey.example", "token")
			if err != nil {
				t.Fatalf("FetchBio: %v", err)
			}
			if bio != tc.want {
				t.Errorf("bio = %q, want %q", bio, tc.want)
			}
		})
	}
}

func TestMisskeyProfileClientErrors(t *testing.T) {
	t.Run("empty token", func(t *testing.T) {
		client := NewMisskeyProfileClient(misskeyProfileTestConfig("http://127.0.0.1:1"))
		if _, err := client.FetchBio(context.Background(), "misskey.example", ""); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("invalid host", func(t *testing.T) {
		client := NewMisskeyProfileClient(misskeyProfileTestConfig("http://127.0.0.1:1"))
		if _, err := client.FetchBio(context.Background(), "misskey.example/path", "token"); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("https required outside dev", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			t.Error("server must not be reached")
		}))
		defer server.Close()
		cfg := &config.Config{HostResolveMap: map[string]string{"misskey.example": server.URL}}
		client := NewMisskeyProfileClient(cfg)
		if _, err := client.FetchBio(context.Background(), "misskey.example", "token"); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("api status errors", func(t *testing.T) {
		for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden, http.StatusInternalServerError} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.WriteHeader(status)
			}))
			client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
			_, err := client.FetchBio(context.Background(), "misskey.example", "token")
			var apiErr *MisskeyAPIError
			if !errors.As(err, &apiErr) || apiErr.StatusCode != status {
				t.Errorf("status %d: err = %v", status, err)
			}
			server.Close()
		}
	})
	t.Run("invalid json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"description":`)
		}))
		defer server.Close()
		client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
		if _, err := client.FetchBio(context.Background(), "misskey.example", "token"); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("response too large", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"description":"`+strings.Repeat("a", maxMisskeyProfileResponse)+`"}`)
		}))
		defer server.Close()
		client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
		if _, err := client.FetchBio(context.Background(), "misskey.example", "token"); err == nil {
			t.Fatal("expected error")
		}
	})
	t.Run("timeout", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			select {
			case <-time.After(time.Second):
			case <-r.Context().Done():
			}
		}))
		defer server.Close()
		client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
		defer cancel()
		if _, err := client.FetchBio(ctx, "misskey.example", "token"); err == nil {
			t.Fatal("expected timeout error")
		}
	})
	t.Run("cross origin redirect blocked", func(t *testing.T) {
		target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			io.WriteString(w, `{"description":"redirected"}`)
		}))
		defer target.Close()
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			http.Redirect(w, r, target.URL+"/api/i", http.StatusTemporaryRedirect)
		}))
		defer server.Close()
		client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
		if _, err := client.FetchBio(context.Background(), "misskey.example", "token"); err == nil {
			t.Fatal("expected redirect error")
		}
	})
	t.Run("same origin redirect allowed", func(t *testing.T) {
		var server *httptest.Server
		server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path == "/api/i" {
				http.Redirect(w, r, server.URL+"/redirected", http.StatusTemporaryRedirect)
				return
			}
			if r.URL.Path != "/redirected" {
				http.NotFound(w, r)
				return
			}
			io.WriteString(w, `{"description":"redirected"}`)
		}))
		defer server.Close()
		client := NewMisskeyProfileClient(misskeyProfileTestConfig(server.URL))
		bio, err := client.FetchBio(context.Background(), "misskey.example", "token")
		if err != nil || bio != "redirected" {
			t.Fatalf("bio=%q err=%v", bio, err)
		}
	})
}
