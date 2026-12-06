package handlers

import (
	"context"
	"net/http"
	"strconv"
	"strings"

	"github.com/puppe1990/amarra-cais/pkg/amarra/view"
	"github.com/puppe1990/amarra-cais/pkg/cais"
	"github.com/puppe1990/amarra-cais/pkg/cais/i18n"
	"github.com/puppe1990/amarra-cais/pkg/cais/meta"
	"github.com/puppe1990/amarra-cais/pkg/cais/session"

	"github.com/puppe1990/libgenbooks/internal/catalog"
	"github.com/puppe1990/libgenbooks/internal/libgen"
	"github.com/puppe1990/libgenbooks/internal/sources"
)

type DownloadHandler struct {
	views    *view.Renderer
	site     meta.Site
	catalog  *i18n.Catalog
	cfg      cais.Config
	books    *catalog.Store
	client   *libgen.Client
	resolver *sources.Chain
}

func NewDownloadHandler(views *view.Renderer, site meta.Site, messages *i18n.Catalog, cfg cais.Config, books *catalog.Store, client *libgen.Client, resolver *sources.Chain) *DownloadHandler {
	return &DownloadHandler{
		views:    views,
		site:     site,
		catalog:  messages,
		cfg:      cfg,
		books:    books,
		client:   client,
		resolver: resolver,
	}
}

func (h *DownloadHandler) t(r *http.Request, key string, args ...any) string {
	return i18n.CatalogOr(r, h.catalog).T(key, args...)
}

func (h *DownloadHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	md5 := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("md5")))
	if !catalog.IsMD5(md5) {
		http.Error(w, h.t(r, "download.missing_md5"), http.StatusBadRequest)
		return
	}
	// The file CDN (booksdl.lc) blocks datacenter IPs and the mirror's get.php
	// now answers browsers with a bare nginx placeholder. Resolve the signed
	// get.php link here, following its redirect to the CDN with the app's user
	// agent, and send the browser straight to the CDN URL so the download uses
	// the reader's residential IP instead of the Cleat box. A libgen link the
	// CDN reports as unsynced is rejected so the chain keeps walking instead of
	// stopping at a link this server cannot prove.
	var unsyncedLibgen bool
	link, err := h.resolver.Resolve(r.Context(), md5, h.acceptForBrowser(&unsyncedLibgen))
	if err == nil {
		h.rememberClick(r, md5, false)
		http.Redirect(w, r, link.URL, http.StatusFound)
		return
	}
	h.rememberClick(r, md5, true)
	if unsyncedLibgen {
		h.writeUnsynced(w, r, md5)
		return
	}
	if ads := h.client.AdsPageURL(md5); ads != "" {
		http.Redirect(w, r, ads, http.StatusFound)
		return
	}
	h.writeDownloadError(w, r, err)
}

// acceptForBrowser filters and rewrites resolved links for the browser. Only
// the libgen handshake link needs the probe — its mirror answers browsers with
// a dead placeholder, so the callback follows the redirect and hands back the
// CDN URL — and a link the mirror or CDN cannot serve sets unsyncedLibgen so
// the page can keep the reader on-site when no other provider answers. IPFS
// gateways were already byte-verified by their provider and do not block
// datacenter IPs.
func (h *DownloadHandler) acceptForBrowser(unsyncedLibgen *bool) sources.Accept {
	return func(ctx context.Context, candidate sources.Link) (sources.Link, bool) {
		if candidate.Provider != sources.NameLibgen {
			return candidate, true
		}
		file := h.client.ResolveBrowserFile(ctx, candidate.URL)
		if file.Unsynced {
			*unsyncedLibgen = true
			return candidate, false
		}
		if file.URL == "" {
			return candidate, false
		}
		candidate.URL = file.URL
		return candidate, true
	}
}

func (h *DownloadHandler) writeUnsynced(w http.ResponseWriter, r *http.Request, md5 string) {
	writeView(w, r, h.views, h.cfg, "app", "download", amarraData(r, h.site, map[string]any{
		"Title":     h.t(r, "download.title"),
		"ActiveNav": "home",
		"Heading":   h.t(r, "download.unsynced_heading"),
		"Message":   h.t(r, "download.unsynced"),
		"AdsURL":    h.client.AdsPageURL(md5),
	}), http.StatusOK)
}

func (h *DownloadHandler) rememberClick(r *http.Request, md5 string, failed bool) {
	rememberDownloadClick(h.books, r, md5, failed)
}

// rememberDownloadClick records a Baixar click in the reader's history; a
// no-op for anonymous requests or a nil catalog.
func rememberDownloadClick(books *catalog.Store, r *http.Request, md5 string, failed bool) {
	if books == nil {
		return
	}
	userID, ok := session.UserID(r)
	if !ok {
		return
	}
	rec := catalog.DownloadRecord{
		UserID:    userID,
		MD5:       md5,
		Title:     strings.TrimSpace(r.URL.Query().Get("title")),
		Author:    strings.TrimSpace(r.URL.Query().Get("author")),
		Extension: strings.TrimSpace(r.URL.Query().Get("ext")),
		Failed:    failed,
	}
	if year, err := strconv.Atoi(r.URL.Query().Get("year")); err == nil {
		rec.Year = year
	}
	fillDownloadFromCatalog(books, &rec)
	_ = books.RecordDownload(rec)
}

func fillDownloadFromCatalog(books *catalog.Store, rec *catalog.DownloadRecord) {
	found, err := books.FindByMD5(rec.MD5)
	if err != nil {
		return
	}
	if rec.Title == "" {
		rec.Title = found.Title
	}
	if rec.Author == "" {
		rec.Author = found.Author
	}
	if rec.Year == 0 {
		rec.Year = found.Year
	}
	if rec.Extension == "" {
		rec.Extension = found.Extension
	}
	if rec.Filesize == 0 {
		rec.Filesize = found.Filesize
	}
}

func (h *DownloadHandler) writeDownloadError(w http.ResponseWriter, r *http.Request, err error) {
	writeView(w, r, h.views, h.cfg, "app", "download", amarraData(r, h.site, map[string]any{
		"Title":     h.t(r, "download.title"),
		"ActiveNav": "home",
		"Message":   h.t(r, "download.failed", err.Error()),
	}), http.StatusOK)
}
