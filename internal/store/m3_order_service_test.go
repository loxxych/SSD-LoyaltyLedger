package store

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"loyaltyledger/internal/domain"
	"loyaltyledger/internal/handler"
	"loyaltyledger/internal/orders"
	"loyaltyledger/internal/router"
	"loyaltyledger/internal/service"
)

func TestOrderServiceFailureDoesNotChangeLedger(t *testing.T) {
	repo, _ := testStore(t)
	ctx := context.Background()
	const orderNumber = "12345678903"
	const timeout = 250 * time.Millisecond
	options := service.Options{TokenTTL: time.Hour, RequestTimeout: timeout, RewardPercent: 5}
	svc := service.New(repo, nil, options)
	token, err := svc.RegisterUser(ctx, "m3-user", "m3-local-password")
	if err != nil {
		t.Fatal(err)
	}
	user, err := svc.Authenticate(ctx, token)
	if err != nil {
		t.Fatal(err)
	}
	// Give the user sufficient funds so a rejected debit cannot pass because of a zero balance.
	seed, err := repo.CreateOrder(ctx, user.ID, "79927398713", orders.Completed, 5)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.FinalizeOrder(ctx, *seed, domain.OrderStatusProcessed, orders.Completed, 5000); err != nil {
		t.Fatal(err)
	}
	validBody := fmt.Sprintf(`{"number":%q,"owner_id":%d,"status":"CREATED","amount":500}`, orderNumber, user.ID)

	cases := []struct {
		name       string
		upstream   int
		body       string
		wantStatus int
		wantCode   string
	}{
		{"foreign-owner", 200, fmt.Sprintf(`{"number":%q,"owner_id":%d,"status":"CREATED","amount":500}`, orderNumber, user.ID+1), 403, "ORDER_OWNER_MISMATCH"},
		{"wrong-number", 200, strings.Replace(validBody, orderNumber, "79927398713", 1), 502, "ORDER_SERVICE_RESPONSE"},
		{"unknown-status", 200, strings.Replace(validBody, "CREATED", "UNKNOWN", 1), 502, "ORDER_SERVICE_RESPONSE"},
		{"negative-amount", 200, strings.Replace(validBody, `"amount":500`, `"amount":-1`, 1), 502, "ORDER_SERVICE_RESPONSE"},
		{"missing-amount", 200, strings.Replace(validBody, `,"amount":500`, "", 1), 502, "ORDER_SERVICE_RESPONSE"},
		{"malformed-json", 200, `{`, 502, "ORDER_SERVICE_RESPONSE"},
		{"upstream-http-error", 503, "", 503, "ORDER_SERVICE_UNAVAILABLE"},
		{"timeout", 0, "", 503, "ORDER_SERVICE_UNAVAILABLE"},
		{"valid-order", 200, validBody, 0, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.upstream == 0 {
					<-r.Context().Done()
					return
				}
				w.WriteHeader(tc.upstream)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer upstream.Close()
			svc := service.New(repo, orders.New(upstream.URL, "", timeout), options)
			api := router.New(handler.New(svc), svc, repo.Ping, false)
			request := func(route, body string, status int) {
				t.Helper()
				r := httptest.NewRequest(http.MethodPost, route, strings.NewReader(body))
				r.Header.Set("Authorization", "Bearer "+token)
				w := httptest.NewRecorder()
				api.ServeHTTP(w, r)
				if w.Code != status {
					t.Fatalf("%s: status=%d, want %d", route, w.Code, status)
				}
				if tc.wantCode != "" {
					var response struct{ Code string }
					if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil || response.Code != tc.wantCode {
						t.Fatalf("%s: code=%q, want %q (decode error: %v)", route, response.Code, tc.wantCode, err)
					}
				}
			}
			uploadStatus, debitStatus := tc.wantStatus, tc.wantStatus
			wantBalance, wantOrders, wantDebits := domain.Balance{Current: 5000}, 1, 0
			if tc.wantStatus == 0 {
				uploadStatus, debitStatus = 202, 200
				wantBalance, wantOrders, wantDebits = domain.Balance{Current: 4000, Withdrawn: 1000}, 2, 1
			}
			request("/api/user/orders", orderNumber, uploadStatus)
			request("/api/user/balance/withdraw", fmt.Sprintf(`{"order":%q,"sum":10}`, orderNumber), debitStatus)
			balance, balanceErr := repo.GetBalance(ctx, user.ID)
			storedOrders, ordersErr := repo.ListOrders(ctx, user.ID, 10, 0)
			debits, debitsErr := repo.GetWithdrawals(ctx, user.ID, 10, 0)
			if balanceErr != nil || ordersErr != nil || debitsErr != nil {
				t.Fatalf("reading ledger: balance=%v orders=%v debits=%v", balanceErr, ordersErr, debitsErr)
			}
			if balance != wantBalance || len(storedOrders) != wantOrders || len(debits) != wantDebits {
				t.Fatalf("balance=%+v orders=%d debits=%d; want %+v/%d/%d", balance, len(storedOrders), len(debits), wantBalance, wantOrders, wantDebits)
			}
			t.Logf("upload=%d debit=%d balance=%s withdrawn=%s orders=%d debit_records=%d", uploadStatus, debitStatus, balance.Current, balance.Withdrawn, len(storedOrders), len(debits))
		})
	}
}
