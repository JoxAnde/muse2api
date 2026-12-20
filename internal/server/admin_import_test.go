package server

import (
	"encoding/json"
	"net/http"
	"testing"

	"muse2api/internal/model"
)

func TestImportCookieFormats(t *testing.T) {
	cases := []struct {
		name    string
		input   string
		want    map[string]string
		missing bool
	}{
		{
			name:  "header",
			input: "hatch_sess=header-sess; hatch_vml=header-vml; hatch_native_auth_device=header-dev; extra=ignored",
			want:  map[string]string{"hatch_sess": "header-sess", "hatch_vml": "header-vml", "hatch_native_auth_device": "header-dev"},
		},
		{
			name:  "json array",
			input: `[{"name":"hatch_sess","value":"array-sess","domain":".muse.ai","path":"/","secure":true},{"name":"hatch_vml","value":"array-vml"},{"name":"hatch_native_auth_device","value":"array-dev"},{"name":"other","value":"ignored"}]`,
			want:  map[string]string{"hatch_sess": "array-sess", "hatch_vml": "array-vml", "hatch_native_auth_device": "array-dev"},
		},
		{
			name:  "json object",
			input: `{"hatch_sess":"object-sess","hatch_vml":"object-vml","other":"ignored"}`,
			want:  map[string]string{"hatch_sess": "object-sess", "hatch_vml": "object-vml"},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, h := testServer(t, &fakeDriver{})
			cookie := adminLogin(t, h)
			payload, _ := json.Marshal(map[string]any{"label": "fmt-" + tc.name, "cookie_header": tc.input})
			rec := adminRequest(h, "POST", "/admin/accounts", string(payload), cookie)
			if rec.Code != http.StatusCreated {
				t.Fatalf("import %d %s", rec.Code, rec.Body.String())
			}
			var out struct {
				Added []model.Account `json:"added"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil || len(out.Added) != 1 {
				t.Fatalf("unexpected import response: %s (%v)", rec.Body.String(), err)
			}
			got, err := s.store.GetAccount(out.Added[0].ID)
			if err != nil {
				t.Fatal(err)
			}
			if len(got.Cookies) != len(tc.want) {
				t.Fatalf("cookies = %v, want %v", got.Cookies, tc.want)
			}
			for name, value := range tc.want {
				if got.Cookies[name] != value {
					t.Fatalf("cookie %s = %q, want %q", name, got.Cookies[name], value)
				}
			}
		})
	}
}

func TestImportCookieMissingErrors(t *testing.T) {
	cases := []struct {
		name  string
		input string
		want  []string
	}{
		{name: "header missing hatch_vml", input: "hatch_sess=only-sess", want: []string{"hatch_vml"}},
		{name: "array missing hatch_sess", input: `[{"name":"hatch_vml","value":"only-vml"}]`, want: []string{"hatch_sess"}},
		{name: "object no required cookies", input: `{"other":"x"}`, want: []string{"hatch_sess", "hatch_vml"}},
		{name: "malformed json array", input: `[{"name":"hatch_sess","value":"s"`, want: []string{"解析失败"}},
		{name: "malformed json object", input: `{"hatch_sess":`, want: []string{"解析失败"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s, h := testServer(t, &fakeDriver{})
			before := len(s.store.ListAccounts())
			cookie := adminLogin(t, h)
			payload, _ := json.Marshal(map[string]any{"label": "bad", "cookie_header": tc.input})
			rec := adminRequest(h, "POST", "/admin/accounts", string(payload), cookie)
			if rec.Code != http.StatusBadRequest {
				t.Fatalf("status = %d body=%s", rec.Code, rec.Body.String())
			}
			for _, want := range tc.want {
				if !containsString(rec.Body.String(), want) {
					t.Fatalf("error %q does not mention %q", rec.Body.String(), want)
				}
			}
			if after := len(s.store.ListAccounts()); after != before {
				t.Fatalf("failed import added account: %d -> %d", before, after)
			}
		})
	}
}

func containsString(s, sub string) bool {
	return len(sub) == 0 || (len(s) >= len(sub) && indexOf(s, sub) >= 0)
}

func indexOf(s, sub string) int {
	for i := 0; i+len(sub) <= len(s); i++ {
		if s[i:i+len(sub)] == sub {
			return i
		}
	}
	return -1
}

func TestAdminAccountWeeklyStopToggle(t *testing.T) {
	s, h := testServer(t, &fakeDriver{})
	cookie := adminLogin(t, h)
	id := s.store.ListAccounts()[0].ID

	rec := adminRequest(h, "GET", "/admin/accounts", "", cookie)
	if rec.Code != http.StatusOK || !containsString(rec.Body.String(), `"stop_on_weekly_exhausted":false`) {
		t.Fatalf("default field missing: %d %s", rec.Code, rec.Body.String())
	}
	if _, err := s.store.UpdateAccount(id, func(a *model.Account) error {
		a.Enabled = true
		a.Status = model.AccountActive
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	rec = adminRequest(h, "PATCH", "/admin/accounts/"+id, `{"stop_on_weekly_exhausted":true}`, cookie)
	if rec.Code != http.StatusOK || !containsString(rec.Body.String(), `"stop_on_weekly_exhausted":true`) {
		t.Fatalf("enable toggle failed: %d %s", rec.Code, rec.Body.String())
	}
	got, err := s.store.GetAccount(id)
	if err != nil || !got.StopOnWeeklyExhausted || !got.Enabled || got.Status != model.AccountActive {
		t.Fatalf("persisted toggle mismatch: %+v err=%v", got, err)
	}
	rec = adminRequest(h, "GET", "/admin/accounts", "", cookie)
	if !containsString(rec.Body.String(), `"stop_on_weekly_exhausted":true`) {
		t.Fatalf("toggle not returned by list: %s", rec.Body.String())
	}
	rec = adminRequest(h, "PATCH", "/admin/accounts/"+id, `{"stop_on_weekly_exhausted":false}`, cookie)
	if rec.Code != http.StatusOK || !containsString(rec.Body.String(), `"stop_on_weekly_exhausted":false`) {
		t.Fatalf("disable toggle failed: %d %s", rec.Code, rec.Body.String())
	}
	got, err = s.store.GetAccount(id)
	if err != nil || got.StopOnWeeklyExhausted {
		t.Fatalf("toggle off not persisted: %+v err=%v", got, err)
	}
}
