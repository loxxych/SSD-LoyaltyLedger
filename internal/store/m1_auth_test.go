package store

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"golang.org/x/crypto/bcrypt"
	"loyaltyledger/internal/domain"
	"loyaltyledger/internal/handler"
	"loyaltyledger/internal/orders"
	"loyaltyledger/internal/router"
	"loyaltyledger/internal/service"
)

// These fixtures use their own PostgreSQL schema, created by testStore.
const m1TestPassword = "m1-local-test-password"

type m1Account struct {
	id    int64
	login string
	token string
}

type m1Fixture struct {
	t     *testing.T
	repo  *Store
	svc   *service.Service
	api   http.Handler
	user  m1Account
	other m1Account
	admin m1Account
}

type m1Route struct {
	method string
	path   string
	body   string
}

func newM1Fixture(t *testing.T) *m1Fixture {
	t.Helper()
	repo, _ := testStore(t)
	remote := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("a rejected auth/role request reached Order Service")
		w.WriteHeader(http.StatusServiceUnavailable)
	}))
	t.Cleanup(remote.Close)
	svc := service.New(repo, orders.New(remote.URL, "", time.Second), service.Options{
		Interval: time.Second, Concurrency: 1, RequestTimeout: time.Second,
		TokenTTL: 24 * time.Hour, RewardPercent: 5,
	})
	f := &m1Fixture{t: t, repo: repo, svc: svc}
	f.api = router.New(handler.New(svc), svc, repo.Ping, false)
	if err := svc.EnsureAdmin(context.Background(), "m1-admin", m1TestPassword); err != nil {
		t.Fatal("create administrator:", err)
	}
	for _, login := range []string{"m1-user", "m1-other"} {
		f.expect(http.MethodPost, "/api/user/register", m1Credentials(login, m1TestPassword), "", http.StatusOK)
	}
	f.user = f.login("m1-user")
	f.other = f.login("m1-other")
	f.admin = f.login("m1-admin")
	return f
}

func m1Credentials(login, password string) string {
	data, err := json.Marshal(map[string]string{"login": login, "password": password})
	if err != nil {
		panic("cannot encode test credentials")
	}
	return string(data)
}

// The fixture is sequential; each subtest gets its own failure context.
func (f *m1Fixture) run(name string, fn func(*testing.T)) {
	parent := f.t
	parent.Run(name, func(t *testing.T) {
		f.t = t
		defer func() { f.t = parent }()
		fn(t)
	})
}

func (f *m1Fixture) request(method, path, body, authorization string) *httptest.ResponseRecorder {
	f.t.Helper()
	r := httptest.NewRequest(method, path, strings.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if method == http.MethodPost && path == "/api/user/orders" {
		r.Header.Set("Content-Type", "text/plain")
	}
	if authorization != "" {
		r.Header.Set("Authorization", authorization)
	}
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	return w
}

func (f *m1Fixture) expect(method, path, body, token string, status int) *httptest.ResponseRecorder {
	f.t.Helper()
	authorization := ""
	if token != "" {
		authorization = "Bearer " + token
	}
	w := f.request(method, path, body, authorization)
	if w.Code != status {
		// Never print the body: login responses contain session tokens.
		f.t.Fatalf("%s %s: status %d, expected %d", method, path, w.Code, status)
	}
	return w
}

func (f *m1Fixture) login(login string) m1Account {
	f.t.Helper()
	w := f.expect(http.MethodPost, "/api/user/login", m1Credentials(login, m1TestPassword), "", http.StatusOK)
	var response struct {
		Token string `json:"token"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Token == "" {
		f.t.Fatal("login did not return a token")
	}
	u, err := f.repo.GetUserByLogin(context.Background(), login)
	if err != nil {
		f.t.Fatal("load fixture user:", err)
	}
	return m1Account{id: u.ID, login: login, token: response.Token}
}

func (f *m1Fixture) adminRoutes() []m1Route {
	return []m1Route{
		{http.MethodGet, "/api/admin/users", ""},
		{http.MethodGet, "/api/admin/orders", ""},
		{http.MethodGet, "/api/admin/stats", ""},
		{http.MethodGet, "/api/admin/stats/export", ""},
		{http.MethodPost, "/api/stats/export", ""},
		{http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/block", f.other.id), `{"blocked":true}`},
	}
}

func (f *m1Fixture) userRoutes() []m1Route {
	return []m1Route{
		{http.MethodGet, "/api/user/orders", ""},
		{http.MethodPost, "/api/user/orders", "79927398713"},
		{http.MethodGet, "/api/user/balance", ""},
		{http.MethodPost, "/api/user/balance/withdraw", `{"order":"12345678903","sum":1}`},
		{http.MethodGet, "/api/user/withdrawals", ""},
	}
}

func (f *m1Fixture) protectedRoutes() []m1Route {
	routes := append(f.adminRoutes(), f.userRoutes()...)
	return append(routes, m1Route{http.MethodGet, "/api/user/me", ""})
}

func (f *m1Fixture) snapshot() string {
	f.t.Helper()
	var result string
	err := f.repo.db.QueryRow(`SELECT jsonb_build_object(
		'users', (SELECT coalesce(jsonb_agg(to_jsonb(u) ORDER BY id), '[]') FROM users u),
		'sessions', (SELECT coalesce(jsonb_agg(to_jsonb(s) ORDER BY token_hash), '[]') FROM sessions s),
		'balances', (SELECT coalesce(jsonb_agg(to_jsonb(b) ORDER BY user_id), '[]') FROM balances b),
		'orders', (SELECT coalesce(jsonb_agg(to_jsonb(o) ORDER BY id), '[]') FROM orders o),
		'withdrawals', (SELECT coalesce(jsonb_agg(to_jsonb(w) ORDER BY id), '[]') FROM withdrawals w)
	)::text`).Scan(&result)
	if err != nil {
		f.t.Fatal("snapshot:", err)
	}
	return result
}

func (f *m1Fixture) unchanged(before string) {
	f.t.Helper()
	if before != f.snapshot() {
		f.t.Fatal("rejected request changed database state")
	}
}

func (f *m1Fixture) profile(account m1Account, role string) {
	f.t.Helper()
	w := f.expect(http.MethodGet, "/api/user/me", "", account.token, http.StatusOK)
	var profile domain.User
	if err := json.Unmarshal(w.Body.Bytes(), &profile); err != nil {
		f.t.Fatal("invalid profile JSON")
	}
	if profile.ID != account.id || profile.Login != account.login || profile.Role != role || profile.Blocked {
		f.t.Fatal("wrong authenticated identity")
	}
	for _, secret := range []string{`"password"`, `"password_hash"`, m1TestPassword, account.token} {
		if strings.Contains(w.Body.String(), secret) {
			f.t.Fatal("profile exposed credential data")
		}
	}
}

func TestM1AuthenticationRequiredMatrix(t *testing.T) {
	f := newM1Fixture(t)
	f.profile(f.user, domain.RoleUser)
	f.profile(f.other, domain.RoleUser)
	f.profile(f.admin, domain.RoleAdmin)
	digest := sha256.Sum256([]byte(f.user.token))
	changed := "0" + f.user.token[1:]
	if changed == f.user.token {
		changed = "1" + f.user.token[1:]
	}
	headers := []struct{ name, value string }{
		{"absent", ""}, {"empty-bearer", "Bearer"}, {"basic", "Basic abc"},
		{"malformed", "Bearer a b"}, {"short-token", "Bearer short"},
		{"unknown-token", "Bearer " + strings.Repeat("f", 64)},
		{"modified-token", "Bearer " + changed},
		{"hash-instead-of-token", "Bearer " + hex.EncodeToString(digest[:])},
	}
	for _, route := range f.protectedRoutes() {
		for _, header := range headers {
			f.run(route.method+" "+route.path+"/"+header.name, func(t *testing.T) {
				before := f.snapshot()
				w := f.request(route.method, route.path, route.body, header.value)
				if w.Code != http.StatusUnauthorized {
					t.Fatalf("status %d, expected 401", w.Code)
				}
				var response struct {
					Code string `json:"code"`
				}
				if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Code != "UNAUTHORIZED" {
					t.Fatal("unexpected authentication error response")
				}
				f.unchanged(before)
			})
		}
	}
}

func TestM1UserCannotAccessAdminRoutes(t *testing.T) {
	f := newM1Fixture(t)
	for _, route := range f.adminRoutes() {
		f.run(route.method+" "+route.path, func(t *testing.T) {
			before := f.snapshot()
			w := f.expect(route.method, route.path, route.body, f.user.token, http.StatusForbidden)
			var response struct {
				Code string `json:"code"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Code != "FORBIDDEN" {
				t.Fatal("unexpected authorization error response")
			}
			f.unchanged(before)
		})
	}
	// The same URL with a different body must not bypass the role check.
	before := f.snapshot()
	f.expect(http.MethodPatch, fmt.Sprintf("/api/admin/users/%d/block", f.other.id), `{"blocked":false}`, f.user.token, http.StatusForbidden)
	f.unchanged(before)
	f.profile(f.other, domain.RoleUser)
}

func TestM1AdminPositiveControls(t *testing.T) {
	f := newM1Fixture(t)
	if _, err := f.repo.CreateOrder(context.Background(), f.other.id, "79927398713", orders.Paid, 5); err != nil {
		t.Fatal("seed administrative order listing:", err)
	}
	for _, route := range f.adminRoutes() {
		if route.method == http.MethodPatch {
			continue
		}
		f.run(route.method+" "+route.path, func(t *testing.T) {
			before := f.snapshot()
			w := f.expect(route.method, route.path, route.body, f.admin.token, http.StatusOK)
			if strings.Contains(route.path, "export") {
				if !strings.Contains(w.Header().Get("Content-Type"), "text/csv") || !strings.Contains(w.Body.String(), "users,3") {
					t.Fatal("administrator did not receive expected CSV")
				}
			} else {
				switch route.path {
				case "/api/admin/users":
					var users []domain.User
					if err := json.Unmarshal(w.Body.Bytes(), &users); err != nil || len(users) != 3 {
						t.Fatal("administrator did not receive all fixture users")
					}
					seen := make(map[int64]bool)
					for _, user := range users {
						seen[user.ID] = true
					}
					if !seen[f.user.id] || !seen[f.other.id] || !seen[f.admin.id] {
						t.Fatal("administrative user list has wrong identities")
					}
				case "/api/admin/orders":
					var orderList []domain.Order
					if err := json.Unmarshal(w.Body.Bytes(), &orderList); err != nil || len(orderList) != 1 || orderList[0].UserID != f.other.id || orderList[0].Number != "79927398713" {
						t.Fatal("administrator did not receive the other user's order")
					}
				case "/api/admin/stats":
					var stats domain.Stats
					if err := json.Unmarshal(w.Body.Bytes(), &stats); err != nil || stats.UserCount != 3 || stats.OrdersCount != 1 || stats.BlockedUsers != 0 {
						t.Fatal("administrative statistics differ from the fixture")
					}
				}
			}
			if strings.Contains(w.Body.String(), "password") || strings.Contains(w.Body.String(), m1TestPassword) {
				t.Fatal("administrative response exposed a password field")
			}
			f.unchanged(before)
		})
	}
	path := fmt.Sprintf("/api/admin/users/%d/block", f.other.id)
	for _, blocked := range []bool{true, false} {
		f.expect(http.MethodPatch, path, fmt.Sprintf(`{"blocked":%t}`, blocked), f.admin.token, http.StatusNoContent)
		u, err := f.repo.GetUserByLogin(context.Background(), f.other.login)
		if err != nil || u.Blocked != blocked {
			t.Fatal("administrator block action was not persisted")
		}
	}
	for _, route := range f.userRoutes() {
		f.run("admin_denied/"+route.method+" "+route.path, func(t *testing.T) {
			before := f.snapshot()
			f.expect(route.method, route.path, route.body, f.admin.token, http.StatusForbidden)
			f.unchanged(before)
		})
	}
	f.profile(f.admin, domain.RoleAdmin)
}

func TestM1NoPrivilegeEscalation(t *testing.T) {
	f := newM1Fixture(t)
	for _, extra := range []string{`"role":"admin"`, `"id":1`, `"blocked":false`} {
		before := f.snapshot()
		body := strings.TrimSuffix(m1Credentials("m1-escalation", m1TestPassword), "}") + "," + extra + "}"
		f.expect(http.MethodPost, "/api/user/register", body, "", http.StatusBadRequest)
		f.unchanged(before)
	}
	before := f.snapshot()
	r := httptest.NewRequest(http.MethodGet, "/api/admin/users?role=admin", nil)
	r.Header.Set("Authorization", "Bearer "+f.user.token)
	r.Header.Set("X-Role", "admin")
	r.Header.Set("X-User-ID", fmt.Sprint(f.admin.id))
	w := httptest.NewRecorder()
	f.api.ServeHTTP(w, r)
	if w.Code != http.StatusForbidden {
		t.Fatalf("spoofed role: status %d, expected 403", w.Code)
	}
	if err := f.svc.EnsureAdmin(context.Background(), f.user.login, m1TestPassword); err == nil {
		t.Fatal("administrator bootstrap promoted an existing user")
	}
	f.unchanged(before)
	f.profile(f.user, domain.RoleUser)
}

func TestM1SessionLifecycleAndCredentialStorage(t *testing.T) {
	f := newM1Fixture(t)
	ctx := context.Background()
	var hashes []string
	for _, account := range []m1Account{f.user, f.other, f.admin} {
		u, err := f.repo.GetUserByLogin(ctx, account.login)
		if err != nil {
			t.Fatal("read stored credentials:", err)
		}
		cost, err := bcrypt.Cost([]byte(u.PasswordHash))
		if err != nil || cost < bcrypt.DefaultCost || u.PasswordHash == m1TestPassword {
			t.Fatal("password is not stored with the required bcrypt cost")
		}
		if bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(m1TestPassword)) != nil || bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte("incorrect-password")) == nil {
			t.Fatal("stored password hash comparison failed")
		}
		for _, prior := range hashes {
			if prior == u.PasswordHash {
				t.Fatal("password salts were reused")
			}
		}
		hashes = append(hashes, u.PasswordHash)
		digest := sha256.Sum256([]byte(account.token))
		var userID int64
		var expiry time.Time
		err = f.repo.db.QueryRow(`SELECT user_id, expires_at FROM sessions WHERE token_hash=$1`, hex.EncodeToString(digest[:])).Scan(&userID, &expiry)
		if err != nil || userID != account.id {
			t.Fatal("session does not store SHA-256 of the issued token")
		}
		remaining := time.Until(expiry)
		if remaining < 23*time.Hour+59*time.Minute || remaining > 24*time.Hour+time.Minute {
			t.Fatal("session TTL differs from configured 24 hours")
		}
		if strings.Contains(f.snapshot(), account.token) {
			t.Fatal("raw session token was persisted")
		}
		before := f.snapshot()
		f.expect(http.MethodPost, "/api/user/login", m1Credentials(account.login, "incorrect-password"), "", http.StatusUnauthorized)
		f.unchanged(before)
	}
	before := f.snapshot()
	f.expect(http.MethodPost, "/api/user/login", m1Credentials("m1-absent", m1TestPassword), "", http.StatusUnauthorized)
	f.unchanged(before)
	second := f.login(f.user.login)
	if second.token == f.user.token {
		t.Fatal("two successful logins issued the same token")
	}
	f.profile(f.user, domain.RoleUser)
	f.profile(second, domain.RoleUser)
	digest := sha256.Sum256([]byte(f.user.token))
	if _, err := f.repo.db.Exec(`UPDATE sessions SET expires_at=now()-interval '1 second' WHERE token_hash=$1`, hex.EncodeToString(digest[:])); err != nil {
		t.Fatal("expire fixture session:", err)
	}
	f.expect(http.MethodGet, "/api/user/me", "", f.user.token, http.StatusUnauthorized)
	f.profile(second, domain.RoleUser)
	third := f.login(f.user.login)
	path := fmt.Sprintf("/api/admin/users/%d/block", f.user.id)
	f.expect(http.MethodPatch, path, `{"blocked":true}`, f.admin.token, http.StatusNoContent)
	var sessions int
	if err := f.repo.db.QueryRow(`SELECT count(*) FROM sessions WHERE user_id=$1`, f.user.id).Scan(&sessions); err != nil || sessions != 0 {
		t.Fatal("block did not revoke all user sessions")
	}
	for _, account := range []m1Account{second, third} {
		for _, route := range f.protectedRoutes() {
			f.expect(route.method, route.path, route.body, account.token, http.StatusUnauthorized)
		}
	}
	f.expect(http.MethodPost, "/api/user/login", m1Credentials(f.user.login, m1TestPassword), "", http.StatusForbidden)
	f.expect(http.MethodPatch, path, `{"blocked":false}`, f.admin.token, http.StatusNoContent)
	f.expect(http.MethodGet, "/api/user/me", "", second.token, http.StatusUnauthorized)
	f.expect(http.MethodGet, "/api/user/me", "", third.token, http.StatusUnauthorized)
	f.profile(f.login(f.user.login), domain.RoleUser)
}
