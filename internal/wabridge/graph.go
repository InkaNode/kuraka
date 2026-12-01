package wabridge

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
	"strconv"
	"strings"
)

// Prefix is where Kuraka serves the Graph API stand-in. Libredesk's
// whatsapp.api_url is the Kuraka address plus this prefix.
const Prefix = "/wa"

var (
	versionSeg = regexp.MustCompile(`^v\d{1,3}\.\d{1,2}$`)
	idSeg      = regexp.MustCompile(`^[A-Za-z0-9_-]{1,64}$`)
)

// route is a parsed Graph request path: /{version}/{id}[/{sub}], or
// /dl/{id} for the media download address the bridge hands out.
type route struct {
	version, id, sub string
	download         bool
}

// parseRoute parses the path after Prefix, as Libredesk builds it:
// {api_url}/{version}/{id} and {api_url}/{version}/{id}/{sub}.
func parseRoute(rest string) (route, bool) {
	parts := strings.Split(strings.Trim(rest, "/"), "/")
	switch {
	case len(parts) == 2 && parts[0] == "dl" && idSeg.MatchString(parts[1]):
		return route{id: parts[1], download: true}, true
	case (len(parts) == 2 || len(parts) == 3) && versionSeg.MatchString(parts[0]) && idSeg.MatchString(parts[1]):
		rt := route{version: parts[0], id: parts[1]}
		if len(parts) == 3 {
			if !idSeg.MatchString(parts[2]) {
				return route{}, false
			}
			rt.sub = parts[2]
		}
		return rt, true
	}
	return route{}, false
}

type targetKind int

const (
	toMeta  targetKind = iota // not ours: an official number, pass on to Meta
	toPhone                   // a QR channel's phone number id
	toWABA                    // a QR channel's WhatsApp Business Account id
	toMedia                   // media the bridge holds
)

// classify decides who owns the id in a request. Ids of QR channels and of
// media the bridge holds are answered here; every other id belongs to an
// official number and goes to Meta unchanged.
func (b *Bridge) classify(id string) (targetKind, *session, *mediaItem) {
	b.mu.RLock()
	for _, s := range b.sessions {
		switch id {
		case s.ch.PhoneNumberID:
			b.mu.RUnlock()
			return toPhone, s, nil
		case s.ch.WABAID:
			b.mu.RUnlock()
			return toWABA, s, nil
		}
	}
	b.mu.RUnlock()
	if it, ok := b.media.get(id); ok {
		if s := b.session(it.channel); s != nil {
			return toMedia, s, it
		}
	}
	return toMeta, nil, nil
}

// authorized reports whether the Authorization header carries the channel's
// access token. Digests are compared so the length is not leaked either.
func authorized(header, token string) bool {
	scheme, value, ok := strings.Cut(strings.TrimSpace(header), " ")
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return false
	}
	a, b := sha256.Sum256([]byte(strings.TrimSpace(value))), sha256.Sum256([]byte(token))
	return subtle.ConstantTimeCompare(a[:], b[:]) == 1
}

func graphError(w http.ResponseWriter, status, code int, message string) {
	raw := make([]byte, 8)
	_, _ = rand.Read(raw)
	typ := "GraphMethodException"
	if code == 190 {
		typ = "OAuthException"
	}
	writeGraph(w, status, map[string]any{"error": map[string]any{
		"message": message, "type": typ, "code": code, "fbtrace_id": hex.EncodeToString(raw),
	}})
}

func writeGraph(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// viaProxy reports requests that came through the public reverse proxy. The
// Graph routes are for Libredesk on the private network only, so these get a
// plain 404 even before the token is looked at.
func viaProxy(r *http.Request) bool {
	for _, h := range []string{"X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "Forwarded", "X-Real-Ip"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	return false
}

// ServeHTTP serves the Graph API stand-in under Prefix.
func (b *Bridge) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if viaProxy(r) {
		http.NotFound(w, r)
		return
	}
	rest := strings.TrimPrefix(r.URL.Path, Prefix)
	rt, ok := parseRoute(rest)
	if !ok {
		graphError(w, http.StatusNotFound, 100, "Unknown path")
		return
	}
	if rt.download {
		b.download(w, r, rt)
		return
	}
	kind, s, it := b.classify(rt.id)
	if kind == toMeta {
		b.upstream.ServeHTTP(w, r)
		return
	}
	if !authorized(r.Header.Get("Authorization"), s.token) {
		graphError(w, http.StatusUnauthorized, 190, "Invalid OAuth access token.")
		return
	}
	get, post := r.Method == http.MethodGet, r.Method == http.MethodPost
	switch {
	case kind == toPhone && get && rt.sub == "":
		writeGraph(w, 200, map[string]any{"id": s.ch.PhoneNumberID, "verified_name": s.ch.Name,
			"display_phone_number": s.display(), "quality_rating": "GREEN"})
	case kind == toPhone && post && rt.sub == "messages":
		b.postMessage(w, r, s)
	case kind == toPhone && post && rt.sub == "media":
		b.uploadMedia(w, r, s)
	case kind == toWABA && get && rt.sub == "":
		writeGraph(w, 200, map[string]any{"id": s.ch.WABAID, "name": s.ch.Name})
	case kind == toWABA && get && rt.sub == "phone_numbers":
		writeGraph(w, 200, map[string]any{"data": []any{map[string]any{"id": s.ch.PhoneNumberID,
			"verified_name": s.ch.Name, "display_phone_number": s.display()}}, "paging": map[string]any{}})
	case kind == toWABA && post && rt.sub == "subscribed_apps":
		writeGraph(w, 200, map[string]bool{"success": true})
	case kind == toWABA && get && (rt.sub == "subscribed_apps" || rt.sub == "message_templates"):
		writeGraph(w, 200, map[string]any{"data": []any{}, "paging": map[string]any{}})
	case kind == toMedia && get && rt.sub == "":
		sum := sha256.Sum256(it.data)
		writeGraph(w, 200, map[string]any{"messaging_product": "whatsapp", "id": it.id, "mime_type": it.mime,
			"sha256": hex.EncodeToString(sum[:]), "file_size": len(it.data), "url": downloadURL(r, it.id)})
	case kind == toMedia && r.Method == http.MethodDelete && rt.sub == "":
		b.media.delete(it.id)
		writeGraph(w, 200, map[string]bool{"success": true})
	default:
		graphError(w, http.StatusBadRequest, 100, "Unsupported request: this number is connected by QR code")
	}
}

// downloadURL is the media address Libredesk fetches next. It carries the
// host Libredesk used, which its media host check accepts as the API host.
func downloadURL(r *http.Request, id string) string {
	scheme := "http"
	if r.TLS != nil {
		scheme = "https"
	}
	return scheme + "://" + r.Host + Prefix + "/dl/" + id
}

func (b *Bridge) download(w http.ResponseWriter, r *http.Request, rt route) {
	it, ok := b.media.get(rt.id)
	if !ok || r.Method != http.MethodGet {
		graphError(w, http.StatusNotFound, 100, "Media not found")
		return
	}
	s := b.session(it.channel)
	if s == nil || !authorized(r.Header.Get("Authorization"), s.token) {
		graphError(w, http.StatusUnauthorized, 190, "Invalid OAuth access token.")
		return
	}
	w.Header().Set("Content-Type", it.mime)
	w.Header().Set("Content-Length", strconv.Itoa(len(it.data)))
	_, _ = w.Write(it.data)
}

// uploadMedia stores a file Libredesk is about to send.
func (b *Bridge) uploadMedia(w http.ResponseWriter, r *http.Request, s *session) {
	r.Body = http.MaxBytesReader(w, r.Body, maxMediaBytes+(1<<20))
	mr, err := r.MultipartReader()
	if err != nil {
		graphError(w, http.StatusBadRequest, 100, "Expected multipart/form-data")
		return
	}
	var kind string
	for {
		part, err := mr.NextPart()
		if err != nil {
			graphError(w, http.StatusBadRequest, 100, "Missing file")
			return
		}
		switch part.FormName() {
		case "type":
			v, _ := io.ReadAll(io.LimitReader(part, 256))
			kind = strings.TrimSpace(string(v))
		case "file":
			data, err := io.ReadAll(io.LimitReader(part, maxMediaBytes+1))
			if err != nil || len(data) > maxMediaBytes {
				graphError(w, http.StatusBadRequest, 100, "File is too large")
				return
			}
			typ := part.Header.Get("Content-Type")
			if typ == "" {
				typ = kind
			}
			if m, _, err := mime.ParseMediaType(typ); err == nil {
				typ = m
			}
			id, err := b.media.put(s.id, data, typ, part.FileName())
			if err != nil {
				graphError(w, http.StatusBadRequest, 100, "File is too large")
				return
			}
			writeGraph(w, 200, map[string]string{"id": id})
			return
		}
	}
}

// newUpstream proxies to Meta unchanged: path, query, Authorization and body.
func newUpstream(target *url.URL) http.Handler {
	return &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.Out.URL.Scheme, pr.Out.URL.Host = target.Scheme, target.Host
			pr.Out.URL.Path, pr.Out.URL.RawPath = strings.TrimPrefix(pr.In.URL.Path, Prefix), ""
			pr.Out.Host = target.Host
		},
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
			graphError(w, http.StatusBadGateway, 2, "Could not reach Meta")
		},
	}
}
