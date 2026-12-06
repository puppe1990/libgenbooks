package zlibrary

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/puppe1990/amarra-cais/pkg/cais/fakedata"
)

type fixtureBook struct {
	ID        int64  `json:"id"`
	Hash      string `json:"hash"`
	Title     string `json:"title"`
	Author    string `json:"author"`
	Extension string `json:"extension"`
	Filesize  int64  `json:"filesize"`
	MD5       string `json:"md5"`
}

// booksPayload renders the API's search envelope for any set of books.
func booksPayload(t *testing.T, books ...fixtureBook) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{"success": 1, "books": books})
	if err != nil {
		t.Fatal(err)
	}
	return payload
}

func TestSearch_SendsMessageInQueryAndParsesBooks(t *testing.T) {
	fakedata.Seed(42)
	title := fakedata.Title()
	author := fakedata.Name()
	query := fakedata.Sentence()
	fixture := booksPayload(t,
		fixtureBook{ID: 124226041, Hash: "4345e0", Title: title, Author: author, Extension: "epub", Filesize: 2828749, MD5: "8fa84457392dcd39d561ad5c9dc30723"},
		fixtureBook{ID: 5731855, Hash: "f0a9d9", Title: fakedata.Title(), Author: fakedata.Name(), Extension: "pdf", Filesize: 100},
	)

	var gotPath, gotQuery, gotBody string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/eapi/user/login" {
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":42,"remix_userkey":"KEY1"}}`))
			return
		}
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("message")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		_, _ = w.Write(fixture)
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()
	books, err := client.Search(context.Background(), query, 1)
	if err != nil {
		t.Fatal(err)
	}
	if gotPath != "/eapi/book/search" || gotQuery != query {
		t.Fatalf("request = %s?message=%q, want the query in the URL", gotPath, gotQuery)
	}
	if !strings.Contains(gotBody, `"page":1`) {
		t.Errorf("body = %q, want the page", gotBody)
	}
	if len(books) != 2 {
		t.Fatalf("books = %+v, want 2", books)
	}
	first := books[0]
	if first.ID != 124226041 || first.Hash != "4345e0" || first.MD5 != "8fa84457392dcd39d561ad5c9dc30723" {
		t.Errorf("first = %+v", first)
	}
	if first.Title != title || first.Author != author || first.Extension != "epub" || first.Filesize != 2828749 {
		t.Errorf("first = %+v, want the fixture fields decoded", first)
	}
}

func TestSearch_LogsInAndSendsTheSessionCookie(t *testing.T) {
	fakedata.Seed(42)
	title := fakedata.Title()
	query := fakedata.Sentence()

	var logins int
	var searchCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			logins++
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":42,"remix_userkey":"KEY1"}}`))
		case "/eapi/book/search":
			searchCookie = r.Header.Get("Cookie")
			if !strings.Contains(searchCookie, "remix_userkey=KEY1") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"success":0,"error":"Access denied"}`))
				return
			}
			_, _ = w.Write(booksPayload(t, fixtureBook{ID: 1, Hash: "abc123", Title: title, Extension: "epub", Filesize: 10, MD5: "8fa84457392dcd39d561ad5c9dc30723"}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()

	books, err := client.Search(context.Background(), query, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 || books[0].Title != title {
		t.Fatalf("books = %+v, want the logged-in search's hit", books)
	}
	if logins != 1 {
		t.Fatalf("logins = %d, want one login", logins)
	}
	if !strings.Contains(searchCookie, "remix_userid=42") {
		t.Errorf("search cookie = %q, want the account session", searchCookie)
	}
}

func TestSearch_ReloginsWhenTheSessionExpires(t *testing.T) {
	fakedata.Seed(42)
	title := fakedata.Title()

	var logins, searches int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			logins++
			key := "K1"
			if logins > 1 {
				key = "K2"
			}
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":7,"remix_userkey":"` + key + `"}}`))
		case "/eapi/book/search":
			searches++
			if strings.Contains(r.Header.Get("Cookie"), "K1") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"success":0,"error":"Invalid credentials"}`))
				return
			}
			_, _ = w.Write(booksPayload(t, fixtureBook{ID: 2, Hash: "h2", Title: title, Extension: "pdf", Filesize: 20, MD5: "m2"}))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()

	books, err := client.Search(context.Background(), title, 1)
	if err != nil {
		t.Fatal(err)
	}
	if len(books) != 1 {
		t.Fatalf("books = %+v, want the re-logged search's hit", books)
	}
	if logins != 2 || searches != 2 {
		t.Fatalf("logins/searches = %d/%d, want one relogin", logins, searches)
	}
}

func TestSearch_SurfacesTheAPIError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/eapi/user/login" {
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":42,"remix_userkey":"KEY1"}}`))
			return
		}
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"success":0,"error":"Requested book not found"}`))
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()
	_, err := client.Search(context.Background(), fakedata.Sentence(), 1)
	if err == nil || !strings.Contains(err.Error(), "Requested book not found") {
		t.Fatalf("err = %v, want the API error text", err)
	}
}

func TestDownloadLink_LogsInWithFormAndSendsTheSessionCookie(t *testing.T) {
	fakedata.Seed(42)
	email := fakedata.Email()
	password := fakedata.Sentence()
	link := fakedata.URL()

	var logins int
	var loginForm, loginType, fileCookie string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			logins++
			loginType = r.Header.Get("Content-Type")
			_ = r.ParseForm()
			loginForm = r.PostFormValue("email") + "/" + r.PostFormValue("password")
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":42,"remix_userkey":"KEY1"}}`))
		case "/eapi/book/1/abc123/file":
			fileCookie = r.Header.Get("Cookie")
			payload, _ := json.Marshal(map[string]any{"success": 1, "file": map[string]string{"downloadLink": link}})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = email
	client.Password = password
	book := Book{ID: 1, Hash: "abc123"}

	got, err := client.DownloadLink(context.Background(), book)
	if err != nil {
		t.Fatal(err)
	}
	if got != link {
		t.Fatalf("link = %q, want %q", got, link)
	}
	if !strings.Contains(loginType, "application/x-www-form-urlencoded") {
		t.Errorf("login content-type = %q, want form-encoded", loginType)
	}
	if loginForm != email+"/"+password {
		t.Errorf("login form = %q, want the configured credentials", loginForm)
	}
	if !strings.Contains(fileCookie, "remix_userid=42") || !strings.Contains(fileCookie, "remix_userkey=KEY1") {
		t.Errorf("file cookie = %q", fileCookie)
	}

	if _, err := client.DownloadLink(context.Background(), book); err != nil {
		t.Fatal(err)
	}
	if logins != 1 {
		t.Errorf("logins = %d, want the session reused", logins)
	}
}

func TestDownloadLink_ReloginsWhenTheSessionExpires(t *testing.T) {
	fakedata.Seed(42)
	link := fakedata.URL()

	var logins, fileCalls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			logins++
			key := "K1"
			if logins > 1 {
				key = "K2"
			}
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":7,"remix_userkey":"` + key + `"}}`))
		case "/eapi/book/2/def456/file":
			fileCalls++
			if strings.Contains(r.Header.Get("Cookie"), "K1") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"success":0,"error":"Please login"}`))
				return
			}
			payload, _ := json.Marshal(map[string]any{"success": 1, "file": map[string]string{"downloadLink": link}})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()
	got, err := client.DownloadLink(context.Background(), Book{ID: 2, Hash: "def456"})
	if err != nil {
		t.Fatal(err)
	}
	if got != link {
		t.Fatalf("link = %q, want %q", got, link)
	}
	if logins != 2 || fileCalls != 2 {
		t.Fatalf("logins/fileCalls = %d/%d, want one relogin", logins, fileCalls)
	}
}

func TestDownloadLink_ReloginsOnInvalidCredentials(t *testing.T) {
	fakedata.Seed(42)
	link := fakedata.URL()

	var logins int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			logins++
			key := "K1"
			if logins > 1 {
				key = "K2"
			}
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":7,"remix_userkey":"` + key + `"}}`))
		case "/eapi/book/5/hash5/file":
			if strings.Contains(r.Header.Get("Cookie"), "K1") {
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(`{"success":0,"error":"Invalid credentials"}`))
				return
			}
			payload, _ := json.Marshal(map[string]any{"success": 1, "file": map[string]string{"downloadLink": link}})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()
	got, err := client.DownloadLink(context.Background(), Book{ID: 5, Hash: "hash5"})
	if err != nil {
		t.Fatal(err)
	}
	if got != link {
		t.Fatalf("link = %q, want %q", got, link)
	}
	if logins != 2 {
		t.Fatalf("logins = %d, want one relogin", logins)
	}
}

func TestDownloadLink_WithoutCredentialsNamesTheEnvVars(t *testing.T) {
	client := New(fakedata.URL())
	_, err := client.DownloadLink(context.Background(), Book{ID: 1, Hash: "abc123"})
	if err == nil || !strings.Contains(err.Error(), "LIBGEN_ZLIB_EMAIL") {
		t.Fatalf("err = %v, want the missing credentials named", err)
	}
}

func TestDownloadLink_RejectsBooksWithoutIDOrHash(t *testing.T) {
	client := New(fakedata.URL())
	if _, err := client.DownloadLink(context.Background(), Book{ID: 0, Hash: "abc"}); err == nil {
		t.Fatal("book without id must fail")
	}
	if _, err := client.DownloadLink(context.Background(), Book{ID: 1}); err == nil {
		t.Fatal("book without hash must fail")
	}
}

func TestQuota_ComesFromTheLoginAndIsCached(t *testing.T) {
	fakedata.Seed(42)
	var logins int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/eapi/user/login" {
			http.NotFound(w, r)
			return
		}
		logins++
		_, _ = w.Write([]byte(`{"success":1,"user":{"id":9,"remix_userkey":"KEY","downloads_today":6,"downloads_limit":10}}`))
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()

	quota, err := client.Quota(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if quota.Used != 6 || quota.Limit != 10 {
		t.Fatalf("quota = %+v, want 6/10", quota)
	}
	if _, err := client.Quota(context.Background()); err != nil {
		t.Fatal(err)
	}
	if logins != 1 {
		t.Fatalf("logins = %d, want the cached session reused", logins)
	}
}

func TestQuota_RefreshesAfterADownload(t *testing.T) {
	fakedata.Seed(42)
	link := fakedata.URL()
	var logins int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			logins++
			used := 6
			if logins > 1 {
				used = 7
			}
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":9,"remix_userkey":"KEY","downloads_today":` +
				fmt.Sprint(used) + `,"downloads_limit":10}}`))
		case "/eapi/book/1/hash1/file":
			payload, _ := json.Marshal(map[string]any{"success": 1, "file": map[string]string{"downloadLink": link}})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()

	if _, err := client.DownloadLink(context.Background(), Book{ID: 1, Hash: "hash1"}); err != nil {
		t.Fatal(err)
	}
	quota, err := client.Quota(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if quota.Used != 7 || logins != 2 {
		t.Fatalf("quota = %+v after %d logins, want a fresh 7/10 reading", quota, logins)
	}
}

func TestSearch_ReportsTheStatusWhenTheBodyIsNotJSON(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/eapi/user/login" {
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":42,"remix_userkey":"KEY1"}}`))
			return
		}
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write([]byte("<html><body>502 Bad Gateway</body></html>"))
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()
	_, err := client.Search(context.Background(), fakedata.Sentence(), 1)
	if err == nil || !strings.Contains(err.Error(), "502") {
		t.Fatalf("err = %v, want the HTTP status named instead of a decode error", err)
	}
}

func TestDownloadLink_FlagsAnExhaustedQuota(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":7,"remix_userkey":"KEY"}}`))
		case "/eapi/book/3/hash3/file":
			_, _ = w.Write([]byte(`{"success":0,"error":"Daily limit reached, please wait until tomorrow"}`))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = fakedata.Email()
	client.Password = fakedata.Sentence()
	_, err := client.DownloadLink(context.Background(), Book{ID: 3, Hash: "hash3"})
	if !errors.Is(err, ErrQuotaExhausted) {
		t.Fatalf("err = %v, want ErrQuotaExhausted", err)
	}
}

func TestDownloadLink_TrimsCredentialsFromTheEnvironment(t *testing.T) {
	fakedata.Seed(42)
	link := fakedata.URL()
	var gotEmail, gotPassword string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/eapi/user/login":
			_ = r.ParseForm()
			gotEmail = r.PostFormValue("email")
			gotPassword = r.PostFormValue("password")
			_, _ = w.Write([]byte(`{"success":1,"user":{"id":7,"remix_userkey":"KEY"}}`))
		case "/eapi/book/4/hash4/file":
			payload, _ := json.Marshal(map[string]any{"success": 1, "file": map[string]string{"downloadLink": link}})
			_, _ = w.Write(payload)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := New(srv.URL)
	client.Email = " someone@example.com "
	client.Password = " secret "
	if _, err := client.DownloadLink(context.Background(), Book{ID: 4, Hash: "hash4"}); err != nil {
		t.Fatal(err)
	}
	if gotEmail != "someone@example.com" || gotPassword != "secret" {
		t.Fatalf("login = %q/%q, want both credentials trimmed", gotEmail, gotPassword)
	}
}
