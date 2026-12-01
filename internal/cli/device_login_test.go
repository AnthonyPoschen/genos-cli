package cli

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestAuthLoginRetriesDroppedTokenPoll(t *testing.T) {
	const accessToken = "login-access-token-abcdefghijklmnopqrstuvwxyz"
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			t.Errorf("device call sent authorization")
		}
		switch r.URL.Path {
		case "/api/v1/auth/device/codes":
			_, _ = io.WriteString(w, `{"deviceCode":"device-1","userCode":"ABCD-EFGH","verificationPath":"/device","expiresIn":120,"interval":5}`)
		case "/api/v1/auth/device/tokens":
			polls++
			if polls == 1 {
				hj, ok := w.(http.Hijacker)
				if !ok {
					t.Errorf("no hijacker")
					return
				}
				conn, _, err := hj.Hijack()
				if err != nil {
					t.Errorf("hijack: %v", err)
					return
				}
				_ = conn.Close()
				return
			}
			_, _ = io.WriteString(w, `{"accessToken":"`+accessToken+`"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ring := &memoryKeyring{}
	opts, stdout, stderr := testOptions(t.TempDir(), server.URL, "env-token-must-not-be-sent", ring)
	var waits []time.Duration
	opts.Sleep = func(d time.Duration) { waits = append(waits, d) }
	if code := Run([]string{"auth", "login"}, opts); code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	if ring.token != accessToken {
		t.Fatal("token was not stored")
	}
	if strings.Contains(stdout.String(), accessToken) || strings.Contains(stderr.String(), accessToken) {
		t.Fatal("access token was printed")
	}
	if !strings.Contains(stdout.String(), "user code: ABCD-EFGH\n") || !strings.Contains(stdout.String(), "token saved to keyring") {
		t.Fatalf("stdout %q", stdout.String())
	}
	if polls != 2 || len(waits) != 1 || waits[0] != 5*time.Second {
		t.Fatalf("polls %d waits %v", polls, waits)
	}
}

func TestAuthLoginRetriesGatewayPoll(t *testing.T) {
	const accessToken = "login-access-token-abcdefghijklmnopqrstuvwxyz"
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/auth/device/codes":
			_, _ = io.WriteString(w, `{"deviceCode":"device-1","userCode":"ABCD-EFGH","verificationPath":"/device","expiresIn":120,"interval":5}`)
		case "/api/v1/auth/device/tokens":
			polls++
			switch polls {
			case 1:
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = io.WriteString(w, `{"error":{"code":"unavailable"}}`)
			case 2:
				w.WriteHeader(http.StatusBadGateway)
			default:
				_, _ = io.WriteString(w, `{"accessToken":"`+accessToken+`"}`)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ring := &memoryKeyring{}
	opts, stdout, stderr := testOptions(t.TempDir(), server.URL, "", ring)
	var waits []time.Duration
	opts.Sleep = func(d time.Duration) { waits = append(waits, d) }
	if code := Run([]string{"auth", "login"}, opts); code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	if ring.token != accessToken {
		t.Fatal("token was not stored")
	}
	if strings.Contains(stdout.String(), accessToken) || strings.Contains(stderr.String(), accessToken) {
		t.Fatal("access token was printed")
	}
	if strings.Count(stderr.String(), "server busy, retrying\n") != 1 {
		t.Fatalf("stderr %q", stderr.String())
	}
	if strings.Contains(stdout.String(), "server busy") {
		t.Fatalf("stdout %q", stdout.String())
	}
	if polls != 3 || len(waits) != 2 || waits[0] != 5*time.Second || waits[1] != 6*time.Second {
		t.Fatalf("polls %d waits %v", polls, waits)
	}
}

func TestAuthLoginStopsOnDeviceErrors(t *testing.T) {
	t.Run("denied", func(t *testing.T) {
		assertLoginStops(t, loginScript{
			tokens: []tokenReply{{status: http.StatusBadRequest, body: `{"error":{"code":"access_denied","message":"user denied the device"}}`}},
			want:   "user denied the device",
			polls:  1,
		})
	})
	t.Run("expired token", func(t *testing.T) {
		assertLoginStops(t, loginScript{
			tokens: []tokenReply{{status: http.StatusBadRequest, body: `{"error":{"code":"expired_token"}}`}},
			want:   "expired_token",
			polls:  1,
		})
	})
	t.Run("codes route missing", func(t *testing.T) {
		assertLoginStops(t, loginScript{
			codeStatus: http.StatusNotFound,
			want:       "device login requires an upcoming Genos API; use genos auth token (PAT) instead",
			polls:      0,
		})
	})
	t.Run("http 500", func(t *testing.T) {
		assertLoginStops(t, loginScript{
			tokens: []tokenReply{{status: http.StatusInternalServerError, body: `{}`}},
			want:   "device login failed with status 500",
			polls:  1,
		})
	})
	t.Run("expiresAt already passed", func(t *testing.T) {
		assertLoginStops(t, loginScript{
			expiresAt: time.Now().Add(-time.Minute).UTC().Format(time.RFC3339),
			want:      "device login expired",
			polls:     0,
		})
	})
}

type tokenReply struct {
	status int
	body   string
}

type loginScript struct {
	codeStatus int
	expiresAt  string
	tokens     []tokenReply
	want       string
	polls      int
}

func assertLoginStops(t *testing.T, script loginScript) {
	t.Helper()
	var polls int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/auth/device/codes":
			if script.codeStatus != 0 {
				w.WriteHeader(script.codeStatus)
				return
			}
			expires := ""
			if script.expiresAt != "" {
				expires = `,"expiresAt":"` + script.expiresAt + `"`
			}
			_, _ = io.WriteString(w, `{"deviceCode":"device-1","userCode":"ABCD-EFGH","verificationPath":"/device","expiresIn":120,"interval":5`+expires+`}`)
		case "/api/v1/auth/device/tokens":
			polls++
			reply := tokenReply{status: http.StatusBadRequest, body: `{"error":{"code":"authorization_pending"}}`}
			if polls <= len(script.tokens) {
				reply = script.tokens[polls-1]
			}
			w.Header().Set("Content-Type", "application/json")
			if reply.status != 0 {
				w.WriteHeader(reply.status)
			}
			_, _ = io.WriteString(w, reply.body)
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	ring := &memoryKeyring{}
	opts, stdout, stderr := testOptions(t.TempDir(), server.URL, "", ring)
	code := Run([]string{"auth", "login"}, opts)
	if code != 1 || ring.token != "" || !strings.Contains(stderr.String(), script.want) {
		t.Fatalf("exit %d stored %t stderr %q", code, ring.token != "", stderr.String())
	}
	if strings.Contains(stderr.String(), "server busy") {
		t.Fatalf("stderr %q", stderr.String())
	}
	if polls != script.polls {
		t.Fatalf("polls %d", polls)
	}
	if script.polls == 0 && strings.Contains(stdout.String(), "token saved") {
		t.Fatalf("stdout %q", stdout.String())
	}
}
