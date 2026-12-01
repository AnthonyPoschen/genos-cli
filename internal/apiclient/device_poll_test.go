package apiclient

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestPollDeviceTokenRetriesTransportError(t *testing.T) {
	const want = "access-token-from-retry"
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/auth/device/tokens" || r.Method != http.MethodPost {
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("Authorization") != "" {
			t.Errorf("poll sent authorization %q", r.Header.Get("Authorization"))
		}
		body, _ := io.ReadAll(r.Body)
		if !strings.Contains(string(body), `"deviceCode":"device-1"`) {
			t.Errorf("body %s", body)
		}
		polls++
		if polls == 1 {
			closePollConn(w)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"accessToken":"`+want+`"}`)
	}))
	defer server.Close()

	var waits []time.Duration
	token, err := New(server.URL, "").PollDeviceToken(
		context.Background(),
		"device-1",
		5*time.Second,
		time.Now().Add(time.Minute),
		func(d time.Duration) { waits = append(waits, d) },
	)
	if err != nil {
		t.Fatal(err)
	}
	if token != want {
		t.Fatal("token mismatch")
	}
	if polls != 2 {
		t.Fatalf("polls %d", polls)
	}
	if len(waits) != 1 || waits[0] != 5*time.Second {
		t.Fatalf("waits %v", waits)
	}
}

func TestPollDeviceTokenTransportErrorStopsAtDeadline(t *testing.T) {
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		polls++
		closePollConn(w)
	}))
	defer server.Close()

	var waits []time.Duration
	_, err := New(server.URL, "").PollDeviceToken(
		context.Background(),
		"device-1",
		time.Hour,
		time.Now().Add(5*time.Second),
		func(d time.Duration) {
			waits = append(waits, d)
			time.Sleep(d)
		},
	)
	if err == nil {
		t.Fatal("expected transport error")
	}
	if strings.Contains(err.Error(), "device login expired") {
		t.Fatal(err)
	}
	if polls != 1 || len(waits) != 1 {
		t.Fatalf("polls %d waits %v err %v", polls, waits, err)
	}
	if waits[0] <= 0 || waits[0] > 6*time.Second {
		t.Fatalf("wait %s", waits[0])
	}
}

func TestPollDeviceTokenTerminalErrorsDoNotRetry(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
		want   string
	}{
		{
			name:   "denied",
			status: http.StatusBadRequest,
			body:   `{"error":{"code":"access_denied","message":"user denied the device"}}`,
			want:   "user denied the device",
		},
		{
			name:   "expired code",
			status: http.StatusBadRequest,
			body:   `{"error":{"code":"expired","message":"code expired"}}`,
			want:   "code expired",
		},
		{
			name:   "expired token without message",
			status: http.StatusBadRequest,
			body:   `{"error":"expired_token"}`,
			want:   "expired_token",
		},
		{
			name:   "server error",
			status: http.StatusInternalServerError,
			body:   `{}`,
			want:   "device login failed with status 500",
		},
		{
			name:   "malformed body",
			status: http.StatusOK,
			body:   `{`,
			want:   "device token response",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			var polls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				polls++
				if polls > 1 {
					_, _ = io.WriteString(w, `{"accessToken":"should-not-be-accepted"}`)
					return
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			defer server.Close()

			var waits []time.Duration
			token, err := New(server.URL, "").PollDeviceToken(
				context.Background(),
				"device-1",
				time.Millisecond,
				time.Now().Add(time.Minute),
				func(d time.Duration) { waits = append(waits, d) },
			)
			if token != "" || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("token %q err %v", token, err)
			}
			if polls != 1 || len(waits) != 0 {
				t.Fatalf("polls %d waits %v", polls, waits)
			}
		})
	}
}

func TestPollDeviceTokenSlowDownAndTooManyRequests(t *testing.T) {
	t.Run("slow_down then pending grows the interval and caps at a minute", func(t *testing.T) {
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
			w.Header().Set("Content-Type", "application/json")
			switch polls {
			case 1:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":"slow_down","message":"slow down"}}`)
			case 2:
				w.WriteHeader(http.StatusBadRequest)
				_, _ = io.WriteString(w, `{"error":{"code":"authorization_pending"}}`)
			default:
				_, _ = io.WriteString(w, `{"token":"fallback-token"}`)
			}
		}))
		defer server.Close()

		var waits []time.Duration
		token, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			58*time.Second,
			time.Now().Add(5*time.Minute),
			func(d time.Duration) { waits = append(waits, d) },
		)
		if err != nil || token != "fallback-token" {
			t.Fatalf("token %q err %v", token, err)
		}
		if polls != 3 {
			t.Fatalf("polls %d", polls)
		}
		if len(waits) != 2 || waits[0] != time.Minute || waits[1] != time.Minute {
			t.Fatalf("waits %v", waits)
		}
	})

	t.Run("http 429 uses the same five second bump", func(t *testing.T) {
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
			if polls == 1 {
				w.WriteHeader(http.StatusTooManyRequests)
				return
			}
			_, _ = io.WriteString(w, `{"accessToken":"after-429"}`)
		}))
		defer server.Close()

		var waits []time.Duration
		token, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			5*time.Second,
			time.Now().Add(time.Minute),
			func(d time.Duration) { waits = append(waits, d) },
		)
		if err != nil || token != "after-429" {
			t.Fatalf("token %q err %v", token, err)
		}
		if len(waits) != 1 || waits[0] != 10*time.Second {
			t.Fatalf("waits %v", waits)
		}
	})

	t.Run("deadline already passed does not poll", func(t *testing.T) {
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
		}))
		defer server.Close()
		_, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			5*time.Second,
			time.Now().Add(-time.Second),
			func(time.Duration) { t.Fatal("slept after deadline") },
		)
		if err == nil || err.Error() != "device login expired" || polls != 0 {
			t.Fatalf("polls %d err %v", polls, err)
		}
	})
}

func TestPollDeviceTokenGatewayStatuses(t *testing.T) {
	t.Run("503 then 502 then success", func(t *testing.T) {
		const want = "token-after-gateway"
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
			w.Header().Set("Content-Type", "application/json")
			switch polls {
			case 1:
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"error":{"code":"unavailable"}}`)
			case 2:
				w.WriteHeader(http.StatusBadGateway)
				_, _ = io.WriteString(w, `bad gateway`)
			default:
				_, _ = io.WriteString(w, `{"accessToken":"`+want+`"}`)
			}
		}))
		defer server.Close()

		var waits []time.Duration
		token, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			5*time.Second,
			time.Now().Add(time.Minute),
			func(d time.Duration) { waits = append(waits, d) },
		)
		if err != nil || token != want {
			t.Fatalf("token %q err %v", token, err)
		}
		if polls != 3 {
			t.Fatalf("polls %d", polls)
		}
		if len(waits) != 2 || waits[0] != 5*time.Second || waits[1] != 6*time.Second {
			t.Fatalf("waits %v", waits)
		}
	})

	t.Run("504 then success", func(t *testing.T) {
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
			if polls == 1 {
				w.WriteHeader(http.StatusGatewayTimeout)
				return
			}
			_, _ = io.WriteString(w, `{"accessToken":"after-504"}`)
		}))
		defer server.Close()

		token, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			5*time.Second,
			time.Now().Add(time.Minute),
			func(time.Duration) {},
		)
		if err != nil || token != "after-504" || polls != 2 {
			t.Fatalf("token %q polls %d err %v", token, polls, err)
		}
	})

	t.Run("503 until device code expiry", func(t *testing.T) {
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
			w.WriteHeader(http.StatusServiceUnavailable)
		}))
		defer server.Close()

		const interval = 40 * time.Millisecond
		var waits []time.Duration
		_, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			interval,
			time.Now().Add(120*time.Millisecond),
			func(d time.Duration) {
				if d <= 0 || d > 100*time.Millisecond {
					t.Fatalf("wait %s", d)
				}
				waits = append(waits, d)
				time.Sleep(d)
			},
		)
		if err == nil || err.Error() != "device login expired" {
			t.Fatalf("polls %d waits %v err %v", polls, waits, err)
		}
		if polls < 2 || len(waits) < 1 {
			t.Fatalf("polls %d waits %v", polls, waits)
		}
	})

	t.Run("500 stays terminal", func(t *testing.T) {
		var polls int
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			polls++
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = io.WriteString(w, `{}`)
		}))
		defer server.Close()

		var waits []time.Duration
		token, err := New(server.URL, "").PollDeviceToken(
			context.Background(),
			"device-1",
			time.Millisecond,
			time.Now().Add(time.Minute),
			func(d time.Duration) { waits = append(waits, d) },
		)
		if token != "" || err == nil || !strings.Contains(err.Error(), "device login failed with status 500") {
			t.Fatalf("token %q err %v", token, err)
		}
		if polls != 1 || len(waits) != 0 {
			t.Fatalf("polls %d waits %v", polls, waits)
		}
	})
}

func TestPollDeviceTokenContextCancel(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `{"accessToken":"should-not-return"}`)
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	token, err := New(server.URL, "").PollDeviceToken(
		ctx,
		"device-1",
		time.Second,
		time.Now().Add(time.Minute),
		func(time.Duration) { t.Fatal("slept after cancel") },
	)
	if token != "" || !errors.Is(err, context.Canceled) {
		t.Fatalf("token %q err %v", token, err)
	}
}

func closePollConn(w http.ResponseWriter) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		http.Error(w, "no hijacker", http.StatusInternalServerError)
		return
	}
	conn, _, err := hj.Hijack()
	if err != nil {
		return
	}
	_ = conn.Close()
}
