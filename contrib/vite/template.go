//go:build !production

package vite

import (
	"fmt"
	"html/template"
	"net/url"
	"path"

	"go.inout.gg/foundations/must"
)

// parseTemplate parses a template from a string.
func parseTemplate(name string, content string) *template.Template {
	return template.Must(template.New(name).Parse(content))
}

// newTemplate creates a new template with Vite support.
func newTemplate(cfg *Config) *template.Template {
	base := must.Must(url.Parse(cfg.ViteAddress))
	viteClientURL := base.JoinPath("@vite/client").String()
	viteReactRefreshURL := base.JoinPath("@react-refresh").String()
	viteClientTemplate := fmt.Sprintf(`<script type="module" src="%s"></script>`, viteClientURL)
	viteReactRefreshTemplate := fmt.Sprintf(`<script type="module">
  import RefreshRuntime from "%s";
  RefreshRuntime.injectIntoGlobalHook(window);
  window.$RefreshReg$ = () => {};
  window.$RefreshSig$ = () => (type) => type;
  window.__vite_plugin_react_preamble_installed__ = true;
</script>`, viteReactRefreshURL)

	tpl := template.New(cfg.TemplateName).Funcs(template.FuncMap{
		"viteResource": func(resource string) template.HTML {
			// URL.Path holds decoded text. Accept both raw and already escaped asset names.
			if decoded, err := url.PathUnescape(resource); err == nil {
				resource = decoded
			}

			// Resolve dot segments within the Vite root before adding the server's base path.
			asset := *base
			asset.Path = path.Join(base.Path, path.Clean("/"+resource))

			//nolint:gosec
			return template.HTML(fmt.Sprintf(`<script type="module" src="%s"></script>`, asset.String()))
		},
	})

	template.Must(tpl.AddParseTree("viteClient", parseTemplate("inertia/viteClient", viteClientTemplate).Tree))
	template.Must(
		tpl.AddParseTree(
			"viteReactRefresh",
			parseTemplate("inertia/viteReactRefresh", viteReactRefreshTemplate).Tree,
		),
	)

	return tpl
}
