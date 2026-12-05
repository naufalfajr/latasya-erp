package handler_test

import (
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/naufal/latasya-erp/internal/testutil"
)

func TestBookLockPage(t *testing.T) {
	t.Parallel()
	ts, db := testServerWithCompany(t)
	admin := loginAsAdmin(t, ts)
	viewerID := testutil.CreateTestUser(t, db, "lock-viewer", "pw", "viewer")
	viewer := []*http.Cookie{{Name: "session_id", Value: testutil.CreateTestSession(t, db, viewerID)}}

	do := func(method string, cookies []*http.Cookie, form string) (int, string) {
		t.Helper()
		req, _ := requestWithCookies(db, method, ts.URL+"/settings/book-lock", cookies, form)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		body, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(body)
	}
	if _, body := do("GET", admin, ""); !strings.Contains(body, "Books are open") {
		t.Error("new books should be open")
	}
	if _, body := do("POST", admin, "locked_through=2999-01-01"); !strings.Contains(body, "Choose a date before today") {
		t.Error("future date should be rejected")
	}
	do("POST", admin, "locked_through=2026-03-31")
	if code, _ := do("POST", viewer, "locked_through="); code != http.StatusForbidden {
		t.Errorf("viewer moved the lock: %d", code)
	}
	code, body := do("GET", viewer, "")
	if code != http.StatusOK || !strings.Contains(body, "2026-03-31") || strings.Contains(body, `name="locked_through"`) {
		t.Errorf("viewer should see the date but no form (status %d)", code)
	}
}
