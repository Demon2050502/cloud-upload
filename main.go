package main

import (
	"crypto/rand"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log"
	"mime/multipart"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

const (
	defaultHost                 = "0.0.0.0"
	defaultPort                 = "8080"
	defaultStoreFolder          = "Pictures"
	defaultStoreSubdir          = "cloud"
	homePreviewLimit            = 6
	defaultPageSize             = 24
	defaultMaxPageSize          = 120
	defaultMaxUploadSize  int64 = 250 << 30 // 250 GB
	sessionCookieName           = "cloud_upload_session"
	sessionCookieDuration       = 30 * 24 * time.Hour
)

var (
	imageExtensions = map[string]struct{}{
		".avif": {}, ".bmp": {}, ".gif": {}, ".heic": {}, ".heif": {}, ".jpeg": {}, ".jpg": {},
		".png": {}, ".svg": {}, ".tif": {}, ".tiff": {}, ".webp": {},
	}
	videoExtensions = map[string]struct{}{
		".3gp": {}, ".avi": {}, ".m4v": {}, ".mkv": {}, ".mov": {}, ".mp4": {}, ".mpeg": {},
		".mpg": {}, ".mts": {}, ".m2ts": {}, ".ogv": {}, ".ts": {}, ".webm": {}, ".wmv": {},
	}
)

//go:embed static/*
var staticFiles embed.FS

type configuration struct {
	ListenAddr    string
	UploadDir     string
	PublicBaseURL string
	MaxUploadSize int64
	DefaultPage   int
	MaxPage       int
	Password      string
	SessionToken  string
}

type application struct {
	config configuration
}

type storedFile struct {
	Name       string    `json:"name"`
	Path       string    `json:"path"`
	Size       int64     `json:"size"`
	ModifiedAt time.Time `json:"modifiedAt"`
	URL        string    `json:"url"`
	Kind       string    `json:"kind"`
	Preview    bool      `json:"preview"`
}

type loginRequest struct {
	Password string `json:"password"`
}

func main() {
	cfg, err := loadConfiguration()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}

	if err := os.MkdirAll(cfg.UploadDir, 0o755); err != nil {
		log.Fatalf("create upload dir: %v", err)
	}

	app := &application{config: cfg}

	staticRoot, err := fs.Sub(staticFiles, "static")
	if err != nil {
		log.Fatalf("prepare static files: %v", err)
	}

	protectedFiles := app.requireSession(http.StripPrefix("/files/", http.FileServer(http.Dir(cfg.UploadDir))))
	protectedAPI := app.requireSession(http.HandlerFunc(app.handleListFiles))
	protectedUpload := app.requireSession(http.HandlerFunc(app.handleUpload))

	mux := http.NewServeMux()
	mux.Handle("GET /", securityHeaders(http.HandlerFunc(handleIndex)))
	mux.Handle("GET /gallery", securityHeaders(http.HandlerFunc(handleIndex)))
	mux.Handle("GET /static/", securityHeaders(http.StripPrefix("/static/", http.FileServer(http.FS(staticRoot)))))
	mux.Handle("GET /healthz", securityHeaders(http.HandlerFunc(handleHealth)))
	mux.Handle("GET /api/config", securityHeaders(http.HandlerFunc(app.handleConfig)))
	mux.Handle("POST /api/session", securityHeaders(http.HandlerFunc(app.handleCreateSession)))
	mux.Handle("DELETE /api/session", securityHeaders(http.HandlerFunc(app.handleDeleteSession)))
	mux.Handle("GET /api/files", securityHeaders(protectedAPI))
	mux.Handle("POST /api/upload", securityHeaders(protectedUpload))
	mux.Handle("GET /files/", securityHeaders(protectedFiles))

	server := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           logRequests(mux),
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       2 * time.Minute,
	}

	log.Printf("cloud-upload running on %s", cfg.ListenAddr)
	log.Printf("saving files to %s", cfg.UploadDir)
	if cfg.PublicBaseURL != "" {
		log.Printf("public base url %s", cfg.PublicBaseURL)
	}
	if cfg.Password != "" {
		log.Printf("password protection enabled")
	}

	if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatalf("server error: %v", err)
	}
}

func loadConfiguration() (configuration, error) {
	uploadDir := resolveUploadDir()
	if custom := strings.TrimSpace(os.Getenv("CLOUD_UPLOAD_DIR")); custom != "" {
		uploadDir = custom
	}

	host := strings.TrimSpace(os.Getenv("HOST"))
	if host == "" {
		host = defaultHost
	}

	port := strings.TrimSpace(os.Getenv("PORT"))
	if port == "" {
		port = defaultPort
	}

	maxUploadSize := defaultMaxUploadSize
	if raw := strings.TrimSpace(os.Getenv("MAX_UPLOAD_SIZE_GB")); raw != "" {
		limitGB, err := strconv.Atoi(raw)
		if err != nil || limitGB <= 0 {
			return configuration{}, fmt.Errorf("invalid MAX_UPLOAD_SIZE_GB: %q", raw)
		}
		maxUploadSize = int64(limitGB) << 30
	}

	pageSize := defaultPageSize
	if raw := strings.TrimSpace(os.Getenv("PAGE_SIZE")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return configuration{}, fmt.Errorf("invalid PAGE_SIZE: %q", raw)
		}
		pageSize = value
	}

	maxPageSize := defaultMaxPageSize
	if raw := strings.TrimSpace(os.Getenv("MAX_PAGE_SIZE")); raw != "" {
		value, err := strconv.Atoi(raw)
		if err != nil || value <= 0 {
			return configuration{}, fmt.Errorf("invalid MAX_PAGE_SIZE: %q", raw)
		}
		maxPageSize = value
	}

	password := strings.TrimSpace(os.Getenv("APP_PASSWORD"))
	sessionToken := ""
	if password != "" {
		token, err := randomToken(32)
		if err != nil {
			return configuration{}, fmt.Errorf("create session token: %w", err)
		}
		sessionToken = token
	}

	return configuration{
		ListenAddr:    host + ":" + port,
		UploadDir:     uploadDir,
		PublicBaseURL: strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"),
		MaxUploadSize: maxUploadSize,
		DefaultPage:   pageSize,
		MaxPage:       maxPageSize,
		Password:      password,
		SessionToken:  sessionToken,
	}, validatePublicBaseURL(strings.TrimRight(strings.TrimSpace(os.Getenv("PUBLIC_BASE_URL")), "/"))
}

func handleIndex(w http.ResponseWriter, r *http.Request) {
	http.ServeFileFS(w, r, staticFiles, "static/index.html")
}

func handleHealth(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func resolveUploadDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".", defaultStoreSubdir)
	}

	return filepath.Join(home, defaultStoreFolder, defaultStoreSubdir)
}

func (app *application) handleConfig(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"uploadDir":        app.config.UploadDir,
		"publicURL":        app.publicBaseURL(r),
		"protected":        app.config.Password != "",
		"authenticated":    app.isAuthenticated(r),
		"homePreviewLimit": homePreviewLimit,
		"defaultPageSize":  app.config.DefaultPage,
		"maxUploadSize":    app.config.MaxUploadSize,
	})
}

func (app *application) handleCreateSession(w http.ResponseWriter, r *http.Request) {
	if app.config.Password == "" {
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "protected": false})
		return
	}

	var payload loginRequest
	if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
		http.Error(w, "invalid login payload", http.StatusBadRequest)
		return
	}

	if payload.Password != app.config.Password {
		http.Error(w, "invalid password", http.StatusUnauthorized)
		return
	}

	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    app.config.SessionToken,
		Path:     "/",
		HttpOnly: true,
		Secure:   app.cookieSecure(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Now().Add(sessionCookieDuration),
		MaxAge:   int(sessionCookieDuration.Seconds()),
	})

	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "protected": true})
}

func (app *application) handleDeleteSession(w http.ResponseWriter, r *http.Request) {
	http.SetCookie(w, &http.Cookie{
		Name:     sessionCookieName,
		Value:    "",
		Path:     "/",
		HttpOnly: true,
		Secure:   app.cookieSecure(r),
		SameSite: http.SameSiteLaxMode,
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
	})

	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (app *application) handleUpload(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, app.config.MaxUploadSize)
	reader, err := r.MultipartReader()
	if err != nil {
		http.Error(w, "invalid multipart request", http.StatusBadRequest)
		return
	}

	var uploaded []storedFile
	var foundFile bool

	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			http.Error(w, "failed to read upload stream", http.StatusBadRequest)
			return
		}

		if part.FileName() == "" {
			_, _ = io.Copy(io.Discard, part)
			_ = part.Close()
			continue
		}

		foundFile = true
		record, saveErr := app.savePart(part)
		_ = part.Close()
		if saveErr != nil {
			http.Error(w, saveErr.Error(), http.StatusBadRequest)
			return
		}

		uploaded = append(uploaded, record)
	}

	if !foundFile {
		http.Error(w, "no files received", http.StatusBadRequest)
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"saved": uploaded,
		"count": len(uploaded),
	})
}

func (app *application) savePart(part *multipart.Part) (storedFile, error) {
	relativePath, err := sanitizeRelativePath(part.FileName())
	if err != nil {
		return storedFile{}, err
	}

	dstPath, dstFile, err := createUniqueFile(app.config.UploadDir, relativePath)
	if err != nil {
		return storedFile{}, fmt.Errorf("create file: %w", err)
	}
	defer dstFile.Close()

	size, err := io.Copy(dstFile, part)
	if err != nil {
		_ = os.Remove(dstPath)
		return storedFile{}, fmt.Errorf("save file: %w", err)
	}

	if err := dstFile.Sync(); err != nil {
		_ = os.Remove(dstPath)
		return storedFile{}, fmt.Errorf("flush file: %w", err)
	}

	info, err := dstFile.Stat()
	if err != nil {
		return storedFile{}, fmt.Errorf("stat file: %w", err)
	}

	relativeStoredPath, err := filepath.Rel(app.config.UploadDir, dstPath)
	if err != nil {
		return storedFile{}, fmt.Errorf("resolve stored path: %w", err)
	}

	return buildStoredFile(filepath.ToSlash(relativeStoredPath), size, info.ModTime()), nil
}

func (app *application) handleListFiles(w http.ResponseWriter, r *http.Request) {
	page := parsePositiveInt(r.URL.Query().Get("page"), 1)
	pageSize := parsePositiveInt(r.URL.Query().Get("pageSize"), app.config.DefaultPage)
	if pageSize > app.config.MaxPage {
		pageSize = app.config.MaxPage
	}
	kindFilter := normalizeKindFilter(r.URL.Query().Get("kind"))

	files, err := collectFiles(app.config.UploadDir)
	if err != nil {
		http.Error(w, "failed to read upload directory", http.StatusInternalServerError)
		return
	}

	if kindFilter != "" {
		filtered := make([]storedFile, 0, len(files))
		for _, file := range files {
			if file.Kind == kindFilter {
				filtered = append(filtered, file)
			}
		}
		files = filtered
	}

	sort.Slice(files, func(i, j int) bool {
		return files[i].ModifiedAt.After(files[j].ModifiedAt)
	})

	total := len(files)
	start := (page - 1) * pageSize
	if start > total {
		start = total
	}

	end := start + pageSize
	if end > total {
		end = total
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"uploadDir": app.config.UploadDir,
		"publicURL": app.publicBaseURL(r),
		"kind":      kindFilter,
		"files":     files[start:end],
		"page":      page,
		"pageSize":  pageSize,
		"total":     total,
		"hasMore":   end < total,
	})
}

func collectFiles(root string) ([]storedFile, error) {
	files := make([]storedFile, 0, 128)

	err := filepath.WalkDir(root, func(entryPath string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}

		info, err := d.Info()
		if err != nil {
			return nil
		}

		relativePath, err := filepath.Rel(root, entryPath)
		if err != nil {
			return nil
		}

		files = append(files, buildStoredFile(filepath.ToSlash(relativePath), info.Size(), info.ModTime()))
		return nil
	})
	if err != nil {
		return nil, err
	}

	return files, nil
}

func buildStoredFile(relativePath string, size int64, modifiedAt time.Time) storedFile {
	kind, preview := detectKind(relativePath)
	return storedFile{
		Name:       path.Base(relativePath),
		Path:       relativePath,
		Size:       size,
		ModifiedAt: modifiedAt,
		URL:        buildFileURL(relativePath),
		Kind:       kind,
		Preview:    preview,
	}
}

func detectKind(name string) (string, bool) {
	ext := strings.ToLower(path.Ext(name))
	if _, ok := imageExtensions[ext]; ok {
		return "image", true
	}
	if _, ok := videoExtensions[ext]; ok {
		return "video", true
	}
	return "other", false
}

func sanitizeRelativePath(raw string) (string, error) {
	raw = strings.ReplaceAll(strings.TrimSpace(raw), "\\", "/")
	raw = strings.Trim(raw, "/")
	if raw == "" {
		return "", errors.New("empty filename")
	}

	parts := strings.Split(raw, "/")
	cleanParts := make([]string, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" || part == "." || part == ".." {
			continue
		}

		part = strings.Map(func(r rune) rune {
			switch r {
			case '<', '>', ':', '"', '|', '?', '*':
				return '_'
			default:
				return r
			}
		}, part)

		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}

		cleanParts = append(cleanParts, part)
	}

	if len(cleanParts) == 0 {
		return "", errors.New("empty filename")
	}

	return path.Clean(strings.Join(cleanParts, "/")), nil
}

func createUniqueFile(root, relativePath string) (string, *os.File, error) {
	relativeDir := path.Dir(relativePath)
	baseName := path.Base(relativePath)
	ext := path.Ext(baseName)
	base := strings.TrimSuffix(baseName, ext)
	if base == "" {
		base = "file"
	}

	targetDir := root
	if relativeDir != "." {
		targetDir = filepath.Join(root, filepath.FromSlash(relativeDir))
		if err := os.MkdirAll(targetDir, 0o755); err != nil {
			return "", nil, err
		}
	}

	for attempt := 0; attempt < 10_000; attempt++ {
		fileName := baseName
		if attempt > 0 {
			fileName = base + " (" + strconv.Itoa(attempt) + ")" + ext
		}

		fullPath := filepath.Join(targetDir, fileName)
		file, err := os.OpenFile(fullPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", nil, err
		}

		return fullPath, file, nil
	}

	return "", nil, errors.New("too many files with the same name")
}

func buildFileURL(relativePath string) string {
	parts := strings.Split(relativePath, "/")
	for i, part := range parts {
		parts[i] = url.PathEscape(part)
	}
	return "/files/" + strings.Join(parts, "/")
}

func normalizeKindFilter(raw string) string {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "", "all":
		return ""
	case "image", "photo", "photos":
		return "image"
	case "video", "videos":
		return "video"
	case "other", "file", "files":
		return "other"
	default:
		return ""
	}
}

func parsePositiveInt(raw string, fallback int) int {
	value, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || value <= 0 {
		return fallback
	}
	return value
}

func randomToken(size int) (string, error) {
	buffer := make([]byte, size)
	if _, err := rand.Read(buffer); err != nil {
		return "", err
	}
	return hex.EncodeToString(buffer), nil
}

func validatePublicBaseURL(raw string) error {
	if raw == "" {
		return nil
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid PUBLIC_BASE_URL: %w", err)
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "example.com" || strings.HasSuffix(host, ".example.com") {
		return errors.New("PUBLIC_BASE_URL uses example.com, which is only a placeholder; set your real IP, domain, or tunnel URL")
	}

	return nil
}

func (app *application) publicBaseURL(r *http.Request) string {
	if app.config.PublicBaseURL != "" {
		return app.config.PublicBaseURL
	}

	scheme := "http"
	if forwardedProto := strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")); forwardedProto != "" {
		scheme = forwardedProto
	} else if r.TLS != nil {
		scheme = "https"
	}

	host := strings.TrimSpace(r.Header.Get("X-Forwarded-Host"))
	if host == "" {
		host = r.Host
	}
	if host == "" {
		host = app.config.ListenAddr
	}

	return scheme + "://" + host
}

func (app *application) cookieSecure(r *http.Request) bool {
	if strings.HasPrefix(app.config.PublicBaseURL, "https://") {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(r.Header.Get("X-Forwarded-Proto")), "https") {
		return true
	}
	return r.TLS != nil
}

func (app *application) isAuthenticated(r *http.Request) bool {
	if app.config.Password == "" {
		return true
	}

	cookie, err := r.Cookie(sessionCookieName)
	if err != nil {
		return false
	}

	return cookie.Value == app.config.SessionToken
}

func (app *application) requireSession(next http.Handler) http.Handler {
	if app.config.Password == "" {
		return next
	}

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !app.isAuthenticated(r) {
			http.Error(w, "authentication required", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	encoder := json.NewEncoder(w)
	encoder.SetIndent("", "  ")
	_ = encoder.Encode(payload)
}

func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		next.ServeHTTP(w, r)
		log.Printf("%s %s %s", r.Method, r.URL.Path, time.Since(start))
	})
}

func securityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-Type-Options", "nosniff")
		w.Header().Set("Referrer-Policy", "same-origin")
		w.Header().Set("X-Frame-Options", "DENY")
		next.ServeHTTP(w, r)
	})
}
