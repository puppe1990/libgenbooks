package libgen

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestResolveBrowserFile_FollowsRedirectToCDN(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("PDFDATA"))
	}))
	t.Cleanup(cdn.Close)

	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cdn.URL+"/get.php?md5="+harryMD5+"&key=K", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(mirror.Close)

	client := New(mirror.URL)
	getURL := mirror.URL + "/get.php?md5=" + harryMD5 + "&key=K"
	file := client.ResolveBrowserFile(context.Background(), getURL)

	want := cdn.URL + "/get.php?md5=" + harryMD5 + "&key=K"
	if file.URL != want {
		t.Fatalf("URL = %q, want the CDN target %q", file.URL, want)
	}
	if file.Unsynced {
		t.Fatal("Unsynced = true, want false when the CDN serves the file")
	}
}

func TestResolveBrowserFile_UnsyncedCDN(t *testing.T) {
	cdn := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte(`<h1>Error</h1><p>File not found. The repositories may not be synchronized, try downloading later`))
	}))
	t.Cleanup(cdn.Close)

	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, cdn.URL+"/get.php?md5="+harryMD5+"&key=K", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(mirror.Close)

	getURL := mirror.URL + "/get.php?md5=" + harryMD5 + "&key=K"
	file := New(mirror.URL).ResolveBrowserFile(context.Background(), getURL)
	if !file.Unsynced {
		t.Fatal("Unsynced = false, want true for the booksdl unsynced HTML")
	}
	if file.URL != "" {
		t.Fatalf("URL = %q, want empty so the handler never redirects to the dead CDN", file.URL)
	}
}

// The mirror answers browser-like user agents with a bare nginx placeholder
// instead of the get.php redirect; sending that page to the reader downloads
// 638 bytes of "Welcome to nginx" as the book.
func TestResolveBrowserFile_RejectsHTMLPlaceholder(t *testing.T) {
	mirror := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		_, _ = w.Write([]byte("<!DOCTYPE html><title>Welcome to nginx!</title>"))
	}))
	t.Cleanup(mirror.Close)

	file := New(mirror.URL).ResolveBrowserFile(context.Background(), mirror.URL+"/get.php?md5="+harryMD5+"&key=K")
	if file.URL != "" || file.Unsynced {
		t.Fatalf("file = %+v, want unusable (empty URL, not unsynced) so the chain walks to Anna's", file)
	}
}

func TestResolveBrowserFile_KeepsDirectFileLink(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write([]byte("EPUBDATA"))
	}))
	t.Cleanup(srv.Close)

	getURL := srv.URL + "/get.php?md5=" + harryMD5 + "&key=K"
	file := New(srv.URL).ResolveBrowserFile(context.Background(), getURL)
	if file.URL != getURL {
		t.Fatalf("URL = %q, want the direct file link %q unchanged", file.URL, getURL)
	}
	if file.Unsynced {
		t.Fatal("Unsynced = true, want false for a direct file response")
	}
}

func TestResolveBrowserFile_FallsBackToGetURLOnTimeout(t *testing.T) {
	old := peekTimeout
	peekTimeout = 80 * time.Millisecond
	t.Cleanup(func() { peekTimeout = old })

	slow := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		time.Sleep(time.Second)
	}))
	t.Cleanup(slow.Close)

	getURL := slow.URL + "/get.php?md5=" + harryMD5 + "&key=K"
	file := New(slow.URL).ResolveBrowserFile(context.Background(), getURL)
	if file.URL != getURL {
		t.Fatalf("URL = %q, want the untouched get.php link so a residential IP still tries", file.URL)
	}
	if file.Unsynced {
		t.Fatal("Unsynced = true, want false on a timeout")
	}
}

func TestResolveBrowserFile_HEADOnly(t *testing.T) {
	var methods []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		methods = append(methods, r.Method)
		w.Header().Set("Content-Type", "text/html; charset=UTF-8")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write([]byte("File not found. The repositories may not be synchronized"))
	}))
	t.Cleanup(srv.Close)

	if !New(srv.URL).ResolveBrowserFile(context.Background(), srv.URL+"/get.php").Unsynced {
		t.Fatal("Unsynced = false, want true")
	}
	if len(methods) != 1 || methods[0] != http.MethodHead {
		t.Fatalf("methods = %v, want a single HEAD (never pull the book through the app)", methods)
	}
}

func TestResolveBrowserFile_EmptyURLIsUnusable(t *testing.T) {
	file := New("https://libgen.li").ResolveBrowserFile(context.Background(), "  ")
	if file.URL != "" || file.Unsynced {
		t.Fatalf("file = %+v, want the zero value", file)
	}
}

func TestUnsyncedCDNResponse(t *testing.T) {
	tests := []struct {
		status int
		ctype  string
		want   bool
	}{
		{500, "text/html; charset=UTF-8", true},
		{404, "text/html", true},
		{500, "", true},
		{200, "application/octet-stream", false},
		{206, "application/pdf", false},
		{403, "text/html", false},
		{502, "text/html", false},
	}
	for _, tc := range tests {
		got := unsyncedCDNResponse(tc.status, tc.ctype)
		if got != tc.want {
			t.Errorf("unsyncedCDNResponse(%d, %q) = %v, want %v", tc.status, tc.ctype, got, tc.want)
		}
	}
}

func TestUnsyncedCDNResponse_IgnoresOffTopicBody(t *testing.T) {
	// sanity: the helper is status+content-type, so a 200 HTML ads page is not unsynced
	if unsyncedCDNResponse(200, "text/html") {
		t.Fatal("200 HTML must not count as an unsynced file CDN")
	}
	if !strings.Contains("text/html; charset=UTF-8", "text/html") {
		t.Fatal("sanity")
	}
}
