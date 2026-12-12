// Package inertiatest helps application tests inspect Inertia endpoint responses.
package inertiatest

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"

	"github.com/go-json-experiment/json"

	"go.segfaultmedaddy.com/inertia/internal/inertiaheader"
	"go.segfaultmedaddy.com/inertia/internal/inertiaprotocol"
)

// Page is the Inertia page returned by an endpoint.
type Page = inertiaprotocol.Page

var (
	pageScript = regexp.MustCompile(`(?is)<script\b([^>]*)>(.*?)</script\s*>`)
	pageAttr   = regexp.MustCompile(`(?i)\sdata-page\s*=`)
	jsonType   = regexp.MustCompile(`(?i)\stype\s*=\s*(?:"application/json"|'application/json')`)
)

// ReadPage decodes the page from either an Inertia JSON response or the
// application/json script in an initial HTML response. It consumes the body.
func ReadPage(response *http.Response) (*Page, error) {
	body, err := io.ReadAll(response.Body)
	if err != nil {
		return nil, fmt.Errorf("inertia: read endpoint response: %w", err)
	}

	mediaType, _, _ := mime.ParseMediaType(response.Header.Get(inertiaheader.HeaderContentType))
	switch {
	case response.Header.Get(inertiaheader.HeaderXInertia) == inertiaheader.HeaderValueTrue:
		// An Inertia visit returns the page directly as JSON.
	case mediaType == inertiaheader.ContentTypeHTML:
		var script []byte

		for _, match := range pageScript.FindAllSubmatch(body, -1) {
			if pageAttr.Match(match[1]) && jsonType.Match(match[1]) {
				script = match[2]
				break
			}
		}

		if script == nil {
			return nil, errors.New("inertia: no page script in HTML response")
		}

		body = script
	default:
		return nil, errors.New("inertia: response is neither an Inertia JSON page nor HTML")
	}

	var page Page

	if err := json.Unmarshal(bytes.TrimSpace(body), &page); err != nil {
		return nil, fmt.Errorf("inertia: decode endpoint page: %w", err)
	}

	if page.Component == "" || page.Props == nil {
		return nil, errors.New("inertia: response does not contain an Inertia page")
	}

	return &page, nil
}

// Reload builds a GET request for a partial reload of page. Callers can add
// application-specific headers and cookies before sending it to the handler.
func Reload(ctx context.Context, page *Page, only, except []string) *http.Request {
	r := httptest.NewRequestWithContext(ctx, http.MethodGet, page.URL, nil)
	r.Header.Set(inertiaheader.HeaderXInertia, inertiaheader.HeaderValueTrue)
	r.Header.Set(inertiaheader.HeaderXInertiaVersion, page.Version)
	r.Header.Set(inertiaheader.HeaderXInertiaPartialComponent, page.Component)
	r.Header.Set("X-Requested-With", "XMLHttpRequest")

	if len(only) > 0 {
		r.Header.Set(inertiaheader.HeaderXInertiaPartialData, strings.Join(only, ","))
	}

	if len(except) > 0 {
		r.Header.Set(inertiaheader.HeaderXInertiaPartialExcept, strings.Join(except, ","))
	}

	return r
}

// LoadDeferred builds a partial reload for one of the page's deferred groups.
func LoadDeferred(ctx context.Context, page *Page, group string) (*http.Request, error) {
	keys := page.DeferredProps[group]
	if len(keys) == 0 {
		return nil, fmt.Errorf("inertia: page %q has no deferred group %q", page.Component, group)
	}

	return Reload(ctx, page, keys, nil), nil
}
