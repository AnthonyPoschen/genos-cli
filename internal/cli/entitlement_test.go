package cli

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
)

func TestServerPlanEntitlements(t *testing.T) {
	planBody := func(interval string, amount int) string {
		return `{
			"plan": {
				"offeringID": "standard",
				"status": "active",
				"interval": "` + interval + `",
				"prices": {
					"monthly": {"amount": 1200, "currency": "usd"},
					"yearly": {"amount": 12000, "currency": "usd"}
				},
				"checkoutURL": "https://billing.example/checkout/sess_test",
				"selectedAmount": ` + strconv.Itoa(amount) + `
			}
		}`
	}

	t.Run("json keeps monthly and yearly prices", func(t *testing.T) {
		for _, interval := range []string{"month", "year"} {
			t.Run(interval, func(t *testing.T) {
				amount := 1200
				if interval == "year" {
					amount = 12000
				}
				rec := &recorder{}
				server := httptest.NewServer(rec.Handler(func(w http.ResponseWriter, r *http.Request) {
					if r.Method != http.MethodGet || r.URL.Path != "/api/v1/servers/srv-1/plan" {
						http.NotFound(w, r)
						return
					}
					w.Header().Set("Content-Type", "application/json")
					_, _ = io.WriteString(w, planBody(interval, amount))
				}))
				defer server.Close()

				opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
				if code := Run([]string{"server", "plan", "srv-1"}, opts); code != 0 {
					t.Fatalf("exit %d stderr %s", code, stderr.String())
				}
				var decoded map[string]any
				if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
					t.Fatalf("stdout %s: %v", stdout.String(), err)
				}
				if _, wrapped := decoded["plan"]; wrapped {
					t.Fatalf("plan wrapped again: %s", stdout.String())
				}
				if decoded["interval"] != interval || decoded["offeringID"] != "standard" || decoded["status"] != "active" {
					t.Fatalf("decoded %+v", decoded)
				}
				if decoded["checkoutURL"] != "https://billing.example/checkout/sess_test" {
					t.Fatalf("checkout URL dropped: %+v", decoded)
				}
				prices, _ := decoded["prices"].(map[string]any)
				monthly, _ := prices["monthly"].(map[string]any)
				yearly, _ := prices["yearly"].(map[string]any)
				if monthly["amount"] != float64(1200) || yearly["amount"] != float64(12000) || decoded["selectedAmount"] != float64(amount) {
					t.Fatalf("prices %+v selected %v", prices, decoded["selectedAmount"])
				}
				hits := rec.snapshot()
				if len(hits) != 1 || hits[0].Auth != "Bearer "+testToken {
					t.Fatalf("hits %+v", hits)
				}
			})
		}
	})

	t.Run("api errors leave stdout empty", func(t *testing.T) {
		cases := []struct {
			status int
			body   string
			want   string
		}{
			{http.StatusUnauthorized, `{"error":{"code":"unauthenticated","message":"sign in required"}}`, "unauthenticated: sign in required"},
			{http.StatusNotFound, `{"error":{"code":"not_found","message":"server not found"}}`, "not_found: server not found"},
			{http.StatusPaymentRequired, `{"error":{"code":"billing_required","message":"subscription inactive"}}`, "billing_required: subscription inactive"},
		}
		for _, tc := range cases {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tc.status)
				_, _ = io.WriteString(w, tc.body)
			}))
			opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
			code := Run([]string{"server", "plan", "srv-1"}, opts)
			server.Close()
			if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("status %d exit %d stdout %q stderr %q", tc.status, code, stdout.String(), stderr.String())
			}
		}
	})

	t.Run("missing plan", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"plan":null}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"server", "plan", "srv-1"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "plan response missing plan") {
			t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
	})

	t.Run("unauthenticated and usage", func(t *testing.T) {
		hits := 0
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			hits++
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, "", nil)
		if code := Run([]string{"server", "plan", "srv-1"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
			t.Fatalf("exit %d hits %d stdout %q stderr %q", code, hits, stdout.String(), stderr.String())
		}

		opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"server", "plan"}, opts); code != 2 {
			t.Fatalf("missing id exit %d stderr %q", code, stderr.String())
		}
		opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"server", "plan", "bad id"}, opts); code != 1 || !strings.Contains(stderr.String(), "invalid server id") {
			t.Fatalf("bad id exit %d stderr %q", code, stderr.String())
		}
	})
}

func TestProfileCapacityEntitlements(t *testing.T) {
	t.Run("empty list still prints capacity", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"servers":[],"profiles":[],"profileCapacity":{"used":0,"limit":2}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "list"}, opts); code != 0 {
			t.Fatalf("exit %d stderr %s", code, stderr.String())
		}
		if !strings.Contains(stdout.String(), "No profiles.\n") || !strings.Contains(stdout.String(), "Capacity: 0/2\n") {
			t.Fatalf("stdout %q", stdout.String())
		}
		if strings.Contains(stdout.String(), "ID") {
			t.Fatalf("empty list printed a table: %q", stdout.String())
		}
	})

	t.Run("at limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"servers":[],"profiles":[{"id":"p1","name":"Alpha","game":{"name":"Factorio"},"serverName":"","selected":true},{"id":"p2","name":"Beta","game":{"name":"Rust"},"serverName":"srv","selected":false}],"profileCapacity":{"used":2,"limit":2}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "list"}, opts); code != 0 {
			t.Fatalf("exit %d stderr %s", code, stderr.String())
		}
		got := stdout.String()
		if !strings.Contains(got, "Capacity: 2/2\n") || !strings.Contains(got, "p1") || !strings.Contains(got, "*") || !strings.Contains(got, "p2") {
			t.Fatalf("stdout %q", got)
		}
	})

	t.Run("api error and unauthenticated", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthenticated","message":"sign in required"}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "list"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "unauthenticated: sign in required") {
			t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
		hits := 0
		closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
		defer closed.Close()
		opts, _, stderr = testOptions(t.TempDir(), closed.URL, "", nil)
		if code := Run([]string{"profile", "list"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
			t.Fatalf("exit %d hits %d stderr %q", code, hits, stderr.String())
		}
		opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "list", "extra"}, opts); code != 2 {
			t.Fatalf("extra arg exit %d stderr %q", code, stderr.String())
		}
	})

	t.Run("games json at limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/profiles/games" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"capacity":{"used":2,"limit":2}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "games"}, opts); code != 0 {
			t.Fatalf("exit %d stderr %s", code, stderr.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		capacity, _ := decoded["capacity"].(map[string]any)
		games, _ := decoded["creatableGames"].([]any)
		setups, _ := decoded["setups"].([]any)
		if capacity["used"] != float64(2) || capacity["limit"] != float64(2) || len(games) != 0 || len(setups) != 0 {
			t.Fatalf("stdout %s", stdout.String())
		}

		limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"profile_capacity","message":"profile limit reached"}}`)
		}))
		defer limited.Close()
		opts, stdout, stderr = testOptions(t.TempDir(), limited.URL, testToken, nil)
		if code := Run([]string{"profile", "games"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "profile_capacity: profile limit reached") {
			t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
		hits := 0
		quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
		defer quiet.Close()
		opts, _, stderr = testOptions(t.TempDir(), quiet.URL, "", nil)
		if code := Run([]string{"profile", "games"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
			t.Fatalf("games token exit %d hits %d stderr %q", code, hits, stderr.String())
		}
	})

	t.Run("create at limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"profile_capacity","message":"profile limit reached"}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "create", "--game", "factorio"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "profile_capacity: profile limit reached") {
			t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
		opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "create"}, opts); code != 2 || !strings.Contains(stderr.String(), "--game") {
			t.Fatalf("missing game exit %d stderr %q", code, stderr.String())
		}
		hits := 0
		quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
		defer quiet.Close()
		opts, _, stderr = testOptions(t.TempDir(), quiet.URL, "", nil)
		if code := Run([]string{"profile", "create", "--game", "factorio"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
			t.Fatalf("create token exit %d hits %d stderr %q", code, hits, stderr.String())
		}
	})

	t.Run("create json includes capacity", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"setup":{"id":"p2","name":"Factorio","game":{"name":"Factorio"}},"capacity":{"used":2,"limit":2}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"profile", "create", "--game", "factorio"}, opts); code != 0 {
			t.Fatalf("exit %d stderr %s", code, stderr.String())
		}
		var decoded map[string]any
		if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
			t.Fatal(err)
		}
		capacity, _ := decoded["capacity"].(map[string]any)
		setup, _ := decoded["setup"].(map[string]any)
		if capacity["used"] != float64(2) || capacity["limit"] != float64(2) || setup["id"] != "p2" {
			t.Fatalf("stdout %s", stdout.String())
		}
	})
}

func TestDashboardJSONEntitlements(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/dashboard" {
			http.NotFound(w, r)
			return
		}
		_, _ = io.WriteString(w, `{"servers":[],"profiles":[],"profileCapacity":{"used":4,"limit":4}}`)
	}))
	defer server.Close()
	opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
	if code := Run([]string{"dashboard"}, opts); code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	capacity, _ := decoded["profileCapacity"].(map[string]any)
	servers, _ := decoded["servers"].([]any)
	profiles, _ := decoded["profiles"].([]any)
	if capacity["used"] != float64(4) || capacity["limit"] != float64(4) || len(servers) != 0 || len(profiles) != 0 {
		t.Fatalf("stdout %s", stdout.String())
	}

	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, `{"error":{"code":"unauthenticated","message":"sign in required"}}`)
	}))
	defer denied.Close()
	opts, stdout, stderr = testOptions(t.TempDir(), denied.URL, testToken, nil)
	if code := Run([]string{"dashboard"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "unauthenticated") {
		t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
	hits := 0
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer quiet.Close()
	opts, _, stderr = testOptions(t.TempDir(), quiet.URL, "", nil)
	if code := Run([]string{"dashboard"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
		t.Fatalf("exit %d hits %d stderr %q", code, hits, stderr.String())
	}
	opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
	if code := Run([]string{"dashboard", "extra"}, opts); code != 2 {
		t.Fatalf("extra exit %d stderr %q", code, stderr.String())
	}
	bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.WriteString(w, `not-json`)
	}))
	defer bad.Close()
	opts, stdout, stderr = testOptions(t.TempDir(), bad.URL, testToken, nil)
	if code := Run([]string{"dashboard"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "not valid JSON") {
		t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestServerProfileListEntitlements(t *testing.T) {
	t.Run("empty at limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"setups":[],"selectedSetupID":"","capacity":{"used":5,"limit":5},"creatableGames":[]}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"server", "profile", "list", "srv-1"}, opts); code != 0 {
			t.Fatalf("exit %d stderr %s", code, stderr.String())
		}
		if stdout.String() != "No profiles.\n" {
			t.Fatalf("stdout %q", stdout.String())
		}
	})

	t.Run("api error and unauthenticated", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusNotFound)
			_, _ = io.WriteString(w, `{"error":{"code":"not_found","message":"server not found"}}`)
		}))
		defer server.Close()
		opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"server", "profile", "list", "srv-1"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "not_found: server not found") {
			t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
		}
		hits := 0
		quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
		defer quiet.Close()
		opts, _, stderr = testOptions(t.TempDir(), quiet.URL, "", nil)
		if code := Run([]string{"server", "profile", "list", "srv-1"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
			t.Fatalf("exit %d hits %d stderr %q", code, hits, stderr.String())
		}
		opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
		if code := Run([]string{"server", "profile", "list", "bad id"}, opts); code != 1 || !strings.Contains(stderr.String(), "invalid server id") {
			t.Fatalf("bad id exit %d stderr %q", code, stderr.String())
		}
	})
}

func TestCopyDestinationLimits(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/api/v1/servers/srv-1/setup-copy-destinations":
			_, _ = io.WriteString(w, `{"destinations":[{"serverID":"srv-2","name":"Beta","capacity":{"used":5,"limit":5},"eligible":false,"reason":"profile_capacity"}]}`)
		case "/api/v1/servers/empty/setup-copy-destinations":
			_, _ = io.WriteString(w, `{"destinations":null}`)
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"not allowed"}}`)
		}
	}))
	defer server.Close()

	opts, stdout, stderr := testOptions(t.TempDir(), server.URL, testToken, nil)
	if code := Run([]string{"profile", "copy", "destinations", "srv-1"}, opts); code != 0 {
		t.Fatalf("exit %d stderr %s", code, stderr.String())
	}
	var decoded map[string]any
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	rows, _ := decoded["destinations"].([]any)
	if len(rows) != 1 {
		t.Fatalf("stdout %s", stdout.String())
	}
	row, _ := rows[0].(map[string]any)
	capacity, _ := row["capacity"].(map[string]any)
	if row["eligible"] != false || row["reason"] != "profile_capacity" || capacity["used"] != float64(5) || capacity["limit"] != float64(5) {
		t.Fatalf("row %+v", row)
	}

	opts, stdout, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
	if code := Run([]string{"profile", "copy", "destinations", "empty"}, opts); code != 0 {
		t.Fatalf("empty exit %d stderr %s", code, stderr.String())
	}
	if err := json.Unmarshal(stdout.Bytes(), &decoded); err != nil {
		t.Fatal(err)
	}
	rows, _ = decoded["destinations"].([]any)
	if len(rows) != 0 {
		t.Fatalf("empty stdout %s", stdout.String())
	}

	opts, stdout, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
	if code := Run([]string{"profile", "copy", "destinations", "nope"}, opts); code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), "forbidden: not allowed") {
		t.Fatalf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
	hits := 0
	quiet := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits++ }))
	defer quiet.Close()
	opts, _, stderr = testOptions(t.TempDir(), quiet.URL, "", nil)
	if code := Run([]string{"profile", "copy", "destinations", "srv-1"}, opts); code != 1 || hits != 0 || !strings.Contains(stderr.String(), "no token") {
		t.Fatalf("token exit %d hits %d stderr %q", code, hits, stderr.String())
	}
	opts, _, stderr = testOptions(t.TempDir(), server.URL, testToken, nil)
	if code := Run([]string{"profile", "copy", "destinations", "bad id"}, opts); code != 1 || !strings.Contains(stderr.String(), "invalid server id") {
		t.Fatalf("bad id exit %d stderr %q", code, stderr.String())
	}
}

func TestEntitlementArgGuards(t *testing.T) {
	r := newRunner(Options{
		Stdout: &bytes.Buffer{},
		Stderr: &bytes.Buffer{},
		Getenv: func(string) string { return "" },
	})
	if code := r.plan(nil); code != 2 {
		t.Fatalf("plan exit %d", code)
	}
	if code := r.plan([]string{"--json"}); code != 2 {
		t.Fatalf("plan flag exit %d", code)
	}
	if code := r.profilesList([]string{"extra"}); code != 2 {
		t.Fatalf("profiles list exit %d", code)
	}
	if code := r.profilesGames([]string{"extra"}); code != 2 {
		t.Fatalf("profiles games exit %d", code)
	}
	if code := r.dashboard([]string{"extra"}); code != 2 {
		t.Fatalf("dashboard exit %d", code)
	}
	if code := r.setups(nil); code != 2 {
		t.Fatalf("setups exit %d", code)
	}
	if code := r.setupCopyDestinations(nil); code != 2 {
		t.Fatalf("destinations exit %d", code)
	}
}
