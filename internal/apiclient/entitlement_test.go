package apiclient

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// Plan, dashboard capacity, library limits, and copy-destination eligibility
// are the entitlement surface this client actually implements. Checkout and
// billing-interval formatting are not client commands.

func TestGetServerPlanEntitlements(t *testing.T) {
	t.Run("preserves monthly and yearly prices", func(t *testing.T) {
		var gotAuth, gotPath string
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			gotAuth = r.Header.Get("Authorization")
			gotPath = r.RequestURI
			if r.Method != http.MethodGet {
				t.Fatalf("method %s", r.Method)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = io.WriteString(w, `{
				"plan": {
					"offeringID": "standard",
					"status": "active",
					"interval": "year",
					"prices": {"monthly": {"amount": 1200, "currency": "usd"}, "yearly": {"amount": 12000, "currency": "usd"}},
					"checkoutURL": "https://billing.example/checkout/sess_test"
				}
			}`)
		}))
		defer server.Close()

		plan, err := New(server.URL, "tok").GetServerPlan(context.Background(), "srv/1")
		if err != nil {
			t.Fatal(err)
		}
		if gotAuth != "Bearer tok" || !strings.Contains(gotPath, "srv%2F1") {
			t.Fatalf("auth %q path %q", gotAuth, gotPath)
		}
		var decoded map[string]any
		if err := json.Unmarshal(plan, &decoded); err != nil {
			t.Fatal(err)
		}
		if decoded["interval"] != "year" || decoded["checkoutURL"] != "https://billing.example/checkout/sess_test" {
			t.Fatalf("plan %+v", decoded)
		}
		prices, _ := decoded["prices"].(map[string]any)
		monthly, _ := prices["monthly"].(map[string]any)
		yearly, _ := prices["yearly"].(map[string]any)
		if monthly["amount"] != float64(1200) || yearly["amount"] != float64(12000) {
			t.Fatalf("prices %+v", prices)
		}
	})

	t.Run("api errors", func(t *testing.T) {
		cases := []struct {
			name   string
			status int
			body   string
			code   string
		}{
			{"unauthenticated", http.StatusUnauthorized, `{"error":{"code":"unauthenticated","message":"sign in required"}}`, "unauthenticated"},
			{"not found", http.StatusNotFound, `{"error":{"code":"not_found","message":"server not found"}}`, "not_found"},
			{"billing", http.StatusPaymentRequired, `{"error":{"code":"billing_required","message":"subscription inactive"}}`, "billing_required"},
			{"empty", http.StatusInternalServerError, ``, ""},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					w.Header().Set("Content-Type", "application/json")
					w.WriteHeader(tc.status)
					_, _ = io.WriteString(w, tc.body)
				}))
				defer server.Close()
				_, err := New(server.URL, "tok").GetServerPlan(context.Background(), "srv-1")
				var apiErr *APIError
				if !errors.As(err, &apiErr) || apiErr.Status != tc.status || apiErr.Code != tc.code {
					t.Fatalf("err %v", err)
				}
			})
		}
	})

	t.Run("malformed and missing plan", func(t *testing.T) {
		for _, body := range []string{`not-json`, `{"plan":null}`, `{}`} {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = io.WriteString(w, body)
			}))
			_, err := New(server.URL, "tok").GetServerPlan(context.Background(), "srv-1")
			server.Close()
			if err == nil {
				t.Fatalf("body %s", body)
			}
			if body == `not-json` && !strings.Contains(err.Error(), "plan response") {
				t.Fatal(err)
			}
			if body != `not-json` && !strings.Contains(err.Error(), "plan response missing plan") {
				t.Fatal(err)
			}
		}
	})

	t.Run("transport", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		origin := server.URL
		server.Close()
		_, err := New(origin, "tok").GetServerPlan(context.Background(), "srv-1")
		var apiErr *APIError
		if err == nil || errors.As(err, &apiErr) {
			t.Fatalf("err %v", err)
		}
	})
}

func TestDashboardCapacity(t *testing.T) {
	t.Run("empty lists and at-limit capacity", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/dashboard" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"profileCapacity":{"used":3,"limit":3}}`)
		}))
		defer server.Close()
		dashboard, err := New(server.URL, "tok").GetDashboard(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if dashboard.Profiles == nil || dashboard.Servers == nil {
			t.Fatalf("nil slices %+v", dashboard)
		}
		if len(dashboard.Profiles) != 0 || len(dashboard.Servers) != 0 {
			t.Fatalf("lists %+v", dashboard)
		}
		if dashboard.ProfileCapacity.Used != 3 || dashboard.ProfileCapacity.Limit != 3 {
			t.Fatalf("capacity %+v", dashboard.ProfileCapacity)
		}
	})

	t.Run("api and decode errors", func(t *testing.T) {
		unauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthenticated","message":"sign in required"}}`)
		}))
		defer unauth.Close()
		_, err := New(unauth.URL, "tok").GetDashboard(context.Background())
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized || apiErr.Code != "unauthenticated" {
			t.Fatal(err)
		}
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `not-json`)
		}))
		defer bad.Close()
		if _, err := New(bad.URL, "tok").GetDashboard(context.Background()); err == nil || !strings.Contains(err.Error(), "dashboard response") {
			t.Fatal(err)
		}
	})

	t.Run("raw json", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{"servers":[],"profiles":[],"profileCapacity":{"used":0,"limit":2}}`)
		}))
		defer server.Close()
		raw, err := New(server.URL, "tok").GetDashboardRaw(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		var decoded map[string]any
		if err := json.Unmarshal(raw, &decoded); err != nil {
			t.Fatal(err)
		}
		capacity, _ := decoded["profileCapacity"].(map[string]any)
		if capacity["limit"] != float64(2) {
			t.Fatalf("raw %s", raw)
		}

		unauth := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusForbidden)
			_, _ = io.WriteString(w, `{"error":{"code":"forbidden","message":"no"}}`)
		}))
		defer unauth.Close()
		if _, err := New(unauth.URL, "tok").GetDashboardRaw(context.Background()); err == nil {
			t.Fatal("expected api error")
		}
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `not-json`)
		}))
		defer bad.Close()
		_, err = New(bad.URL, "tok").GetDashboardRaw(context.Background())
		if err == nil || !strings.Contains(err.Error(), "not valid JSON") {
			t.Fatal(err)
		}
		closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		origin := closed.URL
		closed.Close()
		if _, err := New(origin, "tok").GetDashboardRaw(context.Background()); err == nil {
			t.Fatal("expected transport error")
		}
	})
}

func TestLibraryProfileLimits(t *testing.T) {
	t.Run("at limit hides creatable games", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/profiles/games" || r.Method != http.MethodGet {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"capacity":{"used":2,"limit":2}}`)
		}))
		defer server.Close()
		options, err := New(server.URL, "tok").LibraryProfileOptions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if options.Setups == nil || options.CreatableGames == nil {
			t.Fatalf("nil slices %+v", options)
		}
		if len(options.CreatableGames) != 0 || options.Capacity.Used != 2 || options.Capacity.Limit != 2 {
			t.Fatalf("%+v", options)
		}
	})

	t.Run("api and decode errors", func(t *testing.T) {
		limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"profile_capacity","message":"profile limit reached"}}`)
		}))
		defer limited.Close()
		_, err := New(limited.URL, "tok").LibraryProfileOptions(context.Background())
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "profile_capacity" || apiErr.Status != http.StatusConflict {
			t.Fatal(err)
		}
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{`)
		}))
		defer bad.Close()
		if _, err := New(bad.URL, "tok").LibraryProfileOptions(context.Background()); err == nil || !strings.Contains(err.Error(), "library profile options") {
			t.Fatal(err)
		}
	})

	t.Run("create returns capacity and surfaces the limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || r.URL.Path != "/api/v1/profiles" {
				http.NotFound(w, r)
				return
			}
			body, _ := io.ReadAll(r.Body)
			if !strings.Contains(string(body), `"gameID":"factorio"`) {
				t.Fatalf("body %s", body)
			}
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"setup":{"id":"p2","name":"Factorio"},"capacity":{"used":2,"limit":2}}`)
		}))
		defer server.Close()
		created, err := New(server.URL, "tok").CreateLibraryProfile(context.Background(), "factorio")
		if err != nil || created.Capacity.Used != 2 || created.Capacity.Limit != 2 || created.Setup.ID != "p2" {
			t.Fatalf("%+v %v", created, err)
		}

		limited := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusConflict)
			_, _ = io.WriteString(w, `{"error":{"code":"profile_capacity","message":"profile limit reached"}}`)
		}))
		defer limited.Close()
		_, err = New(limited.URL, "tok").CreateLibraryProfile(context.Background(), "factorio")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "profile_capacity" {
			t.Fatal(err)
		}
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{`)
		}))
		defer bad.Close()
		if _, err := New(bad.URL, "tok").CreateLibraryProfile(context.Background(), "factorio"); err == nil || !strings.Contains(err.Error(), "create library profile") {
			t.Fatal(err)
		}
		closed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
		origin := closed.URL
		closed.Close()
		if _, err := New(origin, "tok").CreateLibraryProfile(context.Background(), "factorio"); err == nil {
			t.Fatal("expected transport error")
		}
	})
}

func TestEntitlementTransportErrors(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	origin := server.URL
	server.Close()
	client := New(origin, "tok")
	ctx := context.Background()
	if _, err := client.GetDashboard(ctx); err == nil {
		t.Fatal("GetDashboard")
	}
	if _, err := client.LibraryProfileOptions(ctx); err == nil {
		t.Fatal("LibraryProfileOptions")
	}
	if _, err := client.ListSetups(ctx, "srv-1"); err == nil {
		t.Fatal("ListSetups")
	}
	if _, err := client.ListSetupCopyDestinations(ctx, "srv-1"); err == nil {
		t.Fatal("ListSetupCopyDestinations")
	}
}

func TestSetupAndCopyCapacity(t *testing.T) {
	t.Run("setups at limit", func(t *testing.T) {
		server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/v1/servers/srv-1/setups" {
				http.NotFound(w, r)
				return
			}
			_, _ = io.WriteString(w, `{"selectedSetupID":"","capacity":{"used":5,"limit":5}}`)
		}))
		defer server.Close()
		chooser, err := New(server.URL, "tok").ListSetups(context.Background(), "srv-1")
		if err != nil {
			t.Fatal(err)
		}
		if chooser.Setups == nil || len(chooser.Setups) != 0 || chooser.Capacity.Used != 5 || chooser.Capacity.Limit != 5 {
			t.Fatalf("%+v", chooser)
		}
		denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, `{"error":{"code":"unauthenticated","message":"sign in required"}}`)
		}))
		defer denied.Close()
		_, err = New(denied.URL, "tok").ListSetups(context.Background(), "srv-1")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
			t.Fatal(err)
		}
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{`)
		}))
		defer bad.Close()
		if _, err := New(bad.URL, "tok").ListSetups(context.Background(), "srv-1"); err == nil || !strings.Contains(err.Error(), "setups response") {
			t.Fatal(err)
		}
	})

	t.Run("copy destinations", func(t *testing.T) {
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
		client := New(server.URL, "tok")
		destinations, err := client.ListSetupCopyDestinations(context.Background(), "srv-1")
		if err != nil || len(destinations) != 1 || destinations[0].Eligible || destinations[0].Capacity.Used != 5 || destinations[0].Reason != "profile_capacity" {
			t.Fatalf("%+v %v", destinations, err)
		}
		empty, err := client.ListSetupCopyDestinations(context.Background(), "empty")
		if err != nil || empty == nil || len(empty) != 0 {
			t.Fatalf("empty %#v %v", empty, err)
		}
		_, err = client.ListSetupCopyDestinations(context.Background(), "nope")
		var apiErr *APIError
		if !errors.As(err, &apiErr) || apiErr.Code != "forbidden" {
			t.Fatal(err)
		}
		bad := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			_, _ = io.WriteString(w, `{`)
		}))
		defer bad.Close()
		if _, err := New(bad.URL, "tok").ListSetupCopyDestinations(context.Background(), "srv-1"); err == nil || !strings.Contains(err.Error(), "setup copy destinations") {
			t.Fatal(err)
		}
	})
}
