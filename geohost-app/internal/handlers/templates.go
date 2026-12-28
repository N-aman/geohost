package handlers

import "net/http"

type StarterTemplate struct {
	ID          string            `json:"id"`
	Name        string            `json:"name"`
	Stack       string            `json:"stack"`
	Description string            `json:"description"`
	Files       map[string]string `json:"files"`
}

// StarterTemplates returns built-in zero-config templates users can deploy in one click.
func StarterTemplates() []StarterTemplate {
	return []StarterTemplate{
		{
			ID:          "landing-minimal",
			Name:        "Minimal Product Landing",
			Stack:       "Static HTML/CSS",
			Description: "Crisp dark product landing page with hero, features, and CTA — instant zero-cold-start edge deploy.",
			Files: map[string]string{
				"index.html": `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Launch on GeoHost</title><style>body{font-family:system-ui,sans-serif;background:#0f1110;color:#f3f4f6;margin:0;padding:4rem 1.5rem;display:flex;justify-content:center}main{max-width:680px}h1{font-size:2.5rem;line-height:1.1;margin:0 0 1rem}p{color:#9ca3af;line-height:1.6}.btn{display:inline-block;margin-top:1.5rem;padding:.75rem 1.25rem;background:#eab308;color:#111;font-weight:700;border-radius:6px;text-decoration:none}</style></head><body><main><h1>Shipped in seconds on GeoHost.</h1><p>This static starter deploys globally behind TLS with zero cold starts, built-in bot-filtered analytics, and cryptographic build receipts.</p><a class="btn" href="https://geohost.site/docs">Read Docs</a></main></body></html>`,
			},
		},
		{
			ID:          "status-card",
			Name:        "Service Health Card",
			Stack:       "Static HTML + Live Fetch",
			Description: "Lightweight status dashboard widget that fetches /api/v1/status and renders component health live.",
			Files: map[string]string{
				"index.html": `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Status Card</title><style>body{font-family:ui-monospace,monospace;background:#111312;color:#e5e7eb;padding:3rem 1.5rem}.card{max-width:520px;margin:auto;border:1px solid #2b2f2c;border-radius:8px;padding:1.5rem;background:#181a18}.ok{color:#22c55e}</style></head><body><div class="card"><h2>Service Status</h2><p id="st">Checking...</p></div><script>fetch('https://geohost.site/api/v1/status').then(r=>r.json()).then(d=>{document.getElementById('st').innerHTML='<span class="ok">● '+d.status.toUpperCase()+'</span> · v'+d.version}).catch(()=>{document.getElementById('st').textContent='Unable to reach status endpoint'})</script></body></html>`,
			},
		},
		{
			ID:          "portfolio-dev",
			Name:        "Developer Portfolio",
			Stack:       "Static HTML/CSS",
			Description: "Clean single-file developer resume/portfolio with projects grid and contact links.",
			Files: map[string]string{
				"index.html": `<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><title>Developer Portfolio</title><style>body{font-family:system-ui,sans-serif;background:#101110;color:#fafafa;max-width:720px;margin:3rem auto;padding:0 1.25rem}h1{margin-bottom:.25rem}.muted{color:#a1a1aa}.grid{display:grid;grid-template-columns:repeat(auto-fit,minmax(220px,1fr));gap:1rem;margin-top:2rem}.card{border:1px solid #27272a;padding:1rem;border-radius:8px;background:#18181b}</style></head><body><h1>Your Name</h1><p class="muted">Full-stack engineer building fast, reliable software.</p><div class="grid"><div class="card"><h3>Project One</h3><p class="muted">Describe what you built and the outcome.</p></div><div class="card"><h3>Project Two</h3><p class="muted">Add a live link, stack tags, and metrics.</p></div></div></body></html>`,
			},
		},
		{
			ID:          "geohost-toml-nextjs",
			Name:        "Next.js App Blueprint",
			Stack:       "Next.js + geohost.toml",
			Description: "Reference geohost.toml + minimal config starter for dynamic gVisor containerized apps.",
			Files: map[string]string{
				"geohost.toml": "project_type = \"dynamic\"\ncontainer_port = 3000\nidle_sleep_minutes = 10\nmax_requests_per_min = 600\nmax_egress_mb = 512\n",
				"index.html":   `<!doctype html><html><body style="font-family:system-ui;background:#111;color:#fff;padding:2rem"><h2>Next.js geohost.toml Blueprint</h2><p>Push your Next.js repo with this <code>geohost.toml</code> to auto-enable scale-to-zero and cost circuit breakers.</p></body></html>`,
			},
		},
	}
}

// PublicTemplatesHandler serves GET /api/v1/templates.
func PublicTemplatesHandler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			WriteJSONError(w, http.StatusMethodNotAllowed, "method not allowed")
			return
		}
		w.Header().Set("Cache-Control", "public, max-age=300")
		WriteJSON(w, http.StatusOK, map[string]any{"templates": StarterTemplates()})
	}
}
