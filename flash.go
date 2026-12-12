package inertia

import (
	"maps"
	"net/http"

	"go.segfaultmedaddy.com/inertia/internal/inertiahttp"
)

// FlashStore reads and writes one-time page data in the application's session.
// LoadFlash must leave the data in the session. SaveFlash replaces it, or clears
// it when passed nil. Applications should scope the store to the current user.
type FlashStore interface {
	LoadFlash(*http.Request) (map[string]any, error)
	SaveFlash(http.ResponseWriter, *http.Request, map[string]any) error
}

// Flash adds data to the next Inertia page. Configure MiddlewareConfig.FlashStore
// to carry the data across redirects. Call Flash before rendering a page.
func Flash(r *http.Request, data map[string]any) {
	scope := inertiahttp.RenderScopeFromRequest(r)
	scope.AddFlash(data)
}

// GetFlashed returns a copy of the pending flash data.
func GetFlashed(r *http.Request) map[string]any {
	return maps.Clone(inertiahttp.RenderScopeFromRequest(r).FlashData())
}

// ForgetFlashed removes keys from the pending flash data.
func ForgetFlashed(r *http.Request, keys ...string) {
	inertiahttp.RenderScopeFromRequest(r).ForgetFlash(keys)
}
