package registry

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// maxJSONBodyBytes caps JSON request bodies so a single request cannot
// exhaust server memory before decoding fails.
const maxJSONBodyBytes = 1 << 20 // 1 MiB

var safeNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.\-]*$`)

// Server represents the registry HTTP server. Registered users live in
// Storage (loaded from and persisted to the data directory), not in a
// server-local map: a server-local map forgot every user on restart,
// which silently reopened the no-users bootstrap state.
type Server struct {
	config  *ServerConfig
	storage *Storage
	mux     *http.ServeMux
}

// SeededUser is one pre-registered account supplied via configuration
// (see NILPKG_USERS). The password is hashed at server creation; the
// account receives a generated API key it can retrieve by logging in.
type SeededUser struct {
	Username string `json:"username"`
	Password string `json:"-"`
}

// ServerConfig holds server configuration
type ServerConfig struct {
	Host        string `json:"host"`
	Port        int    `json:"port"`
	DataDir     string `json:"data_dir"`
	MaxUploadMB int    `json:"max_upload_mb"`
	EnableAuth  bool   `json:"enable_auth"`
	LogLevel    string `json:"log_level"`
	// APIKey, when set, is a static key accepted via X-API-Key or Bearer
	// token (see NILPKG_API_KEY). It is never serialised.
	APIKey string `json:"-"`
	// SeedUsers are accounts created at startup (see NILPKG_USERS).
	SeedUsers []SeededUser `json:"-"`
}

// DefaultServerConfig returns default server configuration. The default
// bind is loopback: publishing a registry on all interfaces must be an
// explicit choice, not the default.
func DefaultServerConfig() *ServerConfig {
	return &ServerConfig{
		Host:        "127.0.0.1",
		Port:        8080,
		DataDir:     "./registry-data",
		MaxUploadMB: 100,
		EnableAuth:  false,
		LogLevel:    "info",
	}
}

// ParseSeedUsers parses the NILPKG_USERS format: comma-separated
// "username:password" pairs, e.g. "alice:s3cret,bob:hunter2".
func ParseSeedUsers(spec string) ([]SeededUser, error) {
	spec = strings.TrimSpace(spec)
	if spec == "" {
		return nil, nil
	}
	var users []SeededUser
	for _, pair := range strings.Split(spec, ",") {
		pair = strings.TrimSpace(pair)
		if pair == "" {
			continue
		}
		username, password, ok := strings.Cut(pair, ":")
		username = strings.TrimSpace(username)
		if !ok || username == "" || password == "" {
			return nil, fmt.Errorf("invalid NILPKG_USERS entry %q: want username:password", pair)
		}
		if !validPackageName(username) {
			return nil, fmt.Errorf("invalid NILPKG_USERS username %q", username)
		}
		users = append(users, SeededUser{Username: username, Password: password})
	}
	return users, nil
}

// ApplyEnvAuth applies NILPKG_API_KEY and NILPKG_USERS from the process
// environment to config. When either is set, authentication is required.
func ApplyEnvAuth(config *ServerConfig) error {
	if key := strings.TrimSpace(os.Getenv("NILPKG_API_KEY")); key != "" {
		config.APIKey = key
		config.EnableAuth = true
	}
	if spec := os.Getenv("NILPKG_USERS"); strings.TrimSpace(spec) != "" {
		users, err := ParseSeedUsers(spec)
		if err != nil {
			return err
		}
		config.SeedUsers = append(config.SeedUsers, users...)
		if len(users) > 0 {
			config.EnableAuth = true
		}
	}
	return nil
}

// AuthConfigured reports whether any authentication is in force: auth
// explicitly enabled, a static API key, or seeded/registered users.
func (s *Server) AuthConfigured() bool {
	if s.config.EnableAuth || s.config.APIKey != "" || len(s.config.SeedUsers) > 0 {
		return true
	}
	return s.storage.UserCount() > 0
}

// NewServer creates a new registry server
func NewServer(config *ServerConfig) (*Server, error) {
	storage, err := NewStorage(config.DataDir)
	if err != nil {
		return nil, fmt.Errorf("failed to initialize storage: %w", err)
	}

	if config.APIKey != "" || len(config.SeedUsers) > 0 {
		config.EnableAuth = true
	}

	server := &Server{
		config:  config,
		storage: storage,
		mux:     http.NewServeMux(),
	}

	for _, seed := range config.SeedUsers {
		if _, exists := storage.GetUser(seed.Username); exists {
			continue
		}
		apiKey, err := newAPIKey()
		if err != nil {
			return nil, fmt.Errorf("failed to issue API key for seeded user %q: %w", seed.Username, err)
		}
		salt := newSalt()
		// RegisterUser persists the account and makes the first-ever
		// user admin, matching the registration path.
		if _, err := storage.RegisterUser(&User{
			ID:           fmt.Sprintf("usr-%d", time.Now().UnixMilli()),
			Username:     seed.Username,
			APIKey:       apiKey,
			PasswordSalt: salt,
			PasswordHash: hashPassword(salt, seed.Password),
			CreatedAt:    time.Now(),
		}); err != nil {
			return nil, fmt.Errorf("failed to seed user %q: %w", seed.Username, err)
		}
	}

	server.setupRoutes()
	return server, nil
}

func (s *Server) setupRoutes() {
	// Health check
	s.mux.HandleFunc("/health", s.handleHealth)

	// API v1 routes
	s.mux.HandleFunc("/api/v1/packages", s.handlePackages)
	s.mux.HandleFunc("/api/v1/packages/search", s.handleSearch)
	s.mux.HandleFunc("/api/v1/packages/publish", s.handlePublish)
	s.mux.HandleFunc("/api/v1/packages/stats", s.handleStats)
	s.mux.HandleFunc("/api/v1/packages/", s.handlePackageByID)

	// Download endpoint
	s.mux.HandleFunc("/api/v1/download/", s.handleDownload)

	// User management
	s.mux.HandleFunc("/api/v1/users/register", s.handleRegister)
	s.mux.HandleFunc("/api/v1/users/login", s.handleLogin)

	// Web UI (basic)
	s.mux.HandleFunc("/", s.handleWebUI)
}

// Start starts the HTTP server
func (s *Server) Start() error {
	addr := fmt.Sprintf("%s:%d", s.config.Host, s.config.Port)
	log.Printf("🚀 Nilang Registry Server starting on %s", addr)
	log.Printf("📦 Data directory: %s", s.config.DataDir)
	log.Printf("🔐 Authentication: %v", s.config.EnableAuth)
	if !s.AuthConfigured() {
		log.Printf("WARNING: registry running WITHOUT authentication on %s: publish/delete are open until the first user registers; set NILPKG_API_KEY or NILPKG_USERS, or bind to 127.0.0.1 only", addr)
	}

	server := &http.Server{
		Addr:         addr,
		Handler:      s.mux,
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 60 * time.Second,
		IdleTimeout:  120 * time.Second,
	}

	return server.ListenAndServe()
}

// --- Handlers ---

func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	s.jsonResponse(w, http.StatusOK, map[string]string{
		"status":  "healthy",
		"version": "0.1.0",
		"time":    time.Now().Format(time.RFC3339),
	})
}

func (s *Server) handlePackages(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		packages := s.storage.ListAll()
		response := &PackageListResponse{
			Packages: packages,
			Total:    len(packages),
			Page:     1,
			PerPage:  len(packages),
		}
		s.jsonResponse(w, http.StatusOK, response)
	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleSearch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req PackageSearchRequest

	if r.Method == http.MethodGet {
		query := r.URL.Query()
		req.Query = query.Get("q")
		req.Author = query.Get("author")
		req.Keyword = query.Get("keyword")
		req.SortBy = query.Get("sort")
		req.Order = query.Get("order")

		if page, err := strconv.Atoi(query.Get("page")); err == nil {
			req.Page = page
		} else {
			req.Page = 1
		}
		if perPage, err := strconv.Atoi(query.Get("per_page")); err == nil {
			req.PerPage = perPage
		} else {
			req.PerPage = 20
		}
	} else {
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			s.errorResponse(w, http.StatusBadRequest, "invalid request body")
			return
		}
	}

	results := s.storage.SearchPackages(&req)
	s.jsonResponse(w, http.StatusOK, map[string]interface{}{
		"packages": results,
		"total":    len(results),
		"query":    req.Query,
	})
}

func (s *Server) handlePublish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	user, ok := s.authenticate(r)
	if !ok {
		s.errorResponse(w, http.StatusUnauthorized, "valid API key required (X-API-Key header or Bearer token)")
		return
	}

	// Parse multipart form
	maxUpload := int64(s.config.MaxUploadMB) * 1024 * 1024
	if err := r.ParseMultipartForm(maxUpload); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "failed to parse form: "+err.Error())
		return
	}

	// Get metadata
	metadataStr := r.FormValue("metadata")
	var publishReq PublishRequest
	if err := json.Unmarshal([]byte(metadataStr), &publishReq); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid metadata")
		return
	}

	// Registry-controlled names must never steer the file outside the upload
	// directory: reduce both to their base names and allowlist the shape.
	if !validPackageName(publishReq.Name) || !validPackageName(publishReq.Version) {
		s.errorResponse(w, http.StatusBadRequest, "invalid package name or version")
		return
	}

	// Ownership: a package name belongs to the user who first published
	// it. Anyone else's key — however valid — does not entitle them to
	// overwrite it. Checked before any bytes hit disk.
	if !s.canModifyPackage(user, publishReq.Name) {
		s.errorResponse(w, http.StatusForbidden, "package is owned by another user")
		return
	}

	// Get uploaded file
	file, _, err := r.FormFile("package")
	if err != nil {
		s.errorResponse(w, http.StatusBadRequest, "package file required")
		return
	}
	defer file.Close()

	safeBase := fmt.Sprintf("%s-%s.nilax", filepath.Base(publishReq.Name), filepath.Base(publishReq.Version))

	// Save the upload to a temporary file in the same directory and only
	// move it into place once it is verified: a rejected re-publish must
	// not destroy the previously published artifact.
	uploadDir := filepath.Join(s.config.DataDir, "uploads")
	filePath := filepath.Join(uploadDir, safeBase)

	dst, err := os.CreateTemp(uploadDir, safeBase+".*.tmp")
	if err != nil {
		s.errorResponse(w, http.StatusInternalServerError, "failed to save file")
		return
	}
	tmpPath := dst.Name()

	// ParseMultipartForm caps memory, not total size: enforce the configured
	// upload ceiling on the byte stream itself. The SHA-256 is computed over
	// the same stream, so the checksum verified below is over exactly the
	// bytes that were received — not over anything the client merely claims.
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(dst, hash), io.LimitReader(file, maxUpload+1))
	_ = dst.Close()
	if err != nil {
		_ = os.Remove(tmpPath)
		s.errorResponse(w, http.StatusInternalServerError, "failed to write file")
		return
	}
	if written > maxUpload {
		_ = os.Remove(tmpPath)
		s.errorResponse(w, http.StatusBadRequest, "package exceeds maximum upload size")
		return
	}

	// Verify the declared checksum against the bytes actually received.
	// Before this, the server copied publishReq.Checksum into the index
	// unverified, so the client's later download-time check compared the
	// file against an attacker-controlled reference value. A declared
	// checksum that does not match rejects the publish; when none is
	// declared, the server-computed sum becomes the index value.
	computedChecksum := hex.EncodeToString(hash.Sum(nil))
	if publishReq.Checksum != "" && !strings.EqualFold(publishReq.Checksum, computedChecksum) {
		_ = os.Remove(tmpPath)
		s.errorResponse(w, http.StatusBadRequest, "checksum mismatch: uploaded bytes do not match the declared checksum")
		return
	}
	checksum := publishReq.Checksum
	if checksum == "" {
		checksum = computedChecksum
	}

	if err := os.Rename(tmpPath, filePath); err != nil {
		_ = os.Remove(tmpPath)
		s.errorResponse(w, http.StatusInternalServerError, "failed to store package file")
		return
	}

	// Create package info
	pkg := &PackageInfo{
		Name:         publishReq.Name,
		Version:      publishReq.Version,
		Description:  publishReq.Description,
		Author:       publishReq.Author,
		AuthorEmail:  publishReq.AuthorEmail,
		License:      publishReq.License,
		DownloadURL:  fmt.Sprintf("/api/v1/download/%s/%s", publishReq.Name, publishReq.Version),
		Checksum:     checksum,
		Size:         written,
		Targets:      publishReq.Targets,
		Dependencies: publishReq.Dependencies,
		Keywords:     publishReq.Keywords,
		PublishedAt:  time.Now(),
		UpdatedAt:    time.Now(),
		Signature:    publishReq.Signature,
	}
	if user != nil {
		pkg.Owner = user.Username
	}

	if err := s.storage.AddPackage(pkg); err != nil {
		s.errorResponse(w, http.StatusInternalServerError, "failed to register package")
		return
	}

	response := &PublishResponse{
		Success:     true,
		PackageID:   pkg.ID,
		DownloadURL: pkg.DownloadURL,
		Message:     fmt.Sprintf("Package %s v%s published successfully", pkg.Name, pkg.Version),
	}

	s.jsonResponse(w, http.StatusCreated, response)
}

func (s *Server) handlePackageByID(w http.ResponseWriter, r *http.Request) {
	// Extract package name from URL: /api/v1/packages/{name}
	path := r.URL.Path
	name := path[len("/api/v1/packages/"):]

	if name == "" {
		s.errorResponse(w, http.StatusBadRequest, "package name required")
		return
	}

	switch r.Method {
	case http.MethodGet:
		pkg, err := s.storage.GetPackageByName(name)
		if err != nil {
			s.errorResponse(w, http.StatusNotFound, "package not found: "+name)
			return
		}
		s.jsonResponse(w, http.StatusOK, pkg)

	case http.MethodDelete:
		user, ok := s.authenticate(r)
		if !ok {
			s.errorResponse(w, http.StatusUnauthorized, "valid API key required (X-API-Key header or Bearer token)")
			return
		}
		if !validPackageName(name) {
			s.errorResponse(w, http.StatusBadRequest, "invalid package name")
			return
		}
		// Storage keys packages by "name@version" ID; resolve the name first
		// so delete-by-name does not always 404.
		pkg, err := s.storage.GetPackageByName(name)
		if err != nil {
			s.errorResponse(w, http.StatusNotFound, "package not found: "+name)
			return
		}
		if !s.canModifyPackage(user, name) {
			s.errorResponse(w, http.StatusForbidden, "package is owned by another user")
			return
		}
		if err := s.storage.DeletePackage(pkg.ID); err != nil {
			s.errorResponse(w, http.StatusNotFound, "package not found: "+name)
			return
		}
		s.jsonResponse(w, http.StatusOK, map[string]string{"message": "deleted"})

	default:
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
	}
}

func (s *Server) handleDownload(w http.ResponseWriter, r *http.Request) {
	// Extract name and version from URL: /api/v1/download/{name}/{version}
	path := r.URL.Path[len("/api/v1/download/"):]
	parts := splitPath(path)

	if len(parts) < 2 {
		s.errorResponse(w, http.StatusBadRequest, "invalid download path")
		return
	}

	name := parts[0]
	version := parts[1]

	if !validPackageName(name) || !validPackageName(version) {
		s.errorResponse(w, http.StatusBadRequest, "invalid download path")
		return
	}

	pkg, err := s.storage.GetPackageByName(name)
	if err != nil {
		s.errorResponse(w, http.StatusNotFound, "package not found")
		return
	}

	if pkg.Version != version {
		s.errorResponse(w, http.StatusNotFound, "version not found")
		return
	}

	// Increment download count
	s.storage.IncrementDownloads(pkg.ID)

	// Serve the file
	filename := fmt.Sprintf("%s-%s.nilax", filepath.Base(name), filepath.Base(version))
	filePath := filepath.Join(s.config.DataDir, "uploads", filename)

	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		s.errorResponse(w, http.StatusNotFound, "package file not found")
		return
	}

	w.Header().Set("Content-Type", "application/octet-stream")
	w.Header().Set("Content-Disposition", fmt.Sprintf("attachment; filename=%s", filename))
	http.ServeFile(w, r, filePath)
}

func (s *Server) handleStats(w http.ResponseWriter, r *http.Request) {
	stats := s.storage.GetStats()
	s.jsonResponse(w, http.StatusOK, stats)
}

func (s *Server) handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.Username == "" || req.Email == "" || req.Password == "" {
		s.errorResponse(w, http.StatusBadRequest, "username, email and password are required")
		return
	}
	if !validPackageName(req.Username) {
		s.errorResponse(w, http.StatusBadRequest, "invalid username")
		return
	}

	apiKey, err := newAPIKey()
	if err != nil {
		s.errorResponse(w, http.StatusInternalServerError, "failed to issue API key")
		return
	}
	salt := newSalt()
	user := &User{
		ID:           fmt.Sprintf("usr-%d", time.Now().UnixMilli()),
		Username:     req.Username,
		Email:        req.Email,
		APIKey:       apiKey,
		PasswordSalt: salt,
		PasswordHash: hashPassword(salt, req.Password),
		CreatedAt:    time.Now(),
	}

	// RegisterUser checks the name, assigns admin to the first-ever user,
	// and persists — atomically, so the account survives a restart.
	created, err := s.storage.RegisterUser(user)
	if err != nil {
		s.errorResponse(w, http.StatusInternalServerError, "failed to register user")
		return
	}
	if !created {
		s.errorResponse(w, http.StatusConflict, "username already taken")
		return
	}

	public := *user
	public.APIKey = ""
	s.jsonResponse(w, http.StatusCreated, map[string]interface{}{
		"message": "user registered successfully",
		"user":    &public,
		"api_key": apiKey,
	})
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		s.errorResponse(w, http.StatusMethodNotAllowed, "method not allowed")
		return
	}

	var req struct {
		Username string `json:"username"`
		Email    string `json:"email"`
		Password string `json:"password"`
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxJSONBodyBytes)
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		s.errorResponse(w, http.StatusBadRequest, "invalid request body")
		return
	}

	user, exists := s.storage.GetUser(req.Username)
	if !exists || (req.Email != "" && user.Email != req.Email) {
		s.errorResponse(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	if subtle.ConstantTimeCompare([]byte(hashPassword(user.PasswordSalt, req.Password)), []byte(user.PasswordHash)) != 1 {
		s.errorResponse(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	public := *user
	public.APIKey = ""
	s.jsonResponse(w, http.StatusOK, map[string]interface{}{
		"message": "login successful",
		"user":    &public,
		"api_key": user.APIKey,
	})
}

// authenticate resolves the request to the user its API key belongs to.
// Publish and delete always require a key once any user exists; when the
// server also runs with EnableAuth, keys are required unconditionally.
// The second return value reports whether the request is authenticated at
// all; the user is nil only for the bootstrap case (a server that has
// never had a user, with auth not enforced), where there is no identity
// to resolve to. Because users are persisted, that state no longer
// returns after a restart once anyone has registered.
func (s *Server) authenticate(r *http.Request) (*User, bool) {
	key := r.Header.Get("X-API-Key")
	if auth := r.Header.Get("Authorization"); key == "" && strings.HasPrefix(auth, "Bearer ") {
		key = strings.TrimPrefix(auth, "Bearer ")
	}
	if s.storage.UserCount() == 0 && !s.config.EnableAuth {
		// Fresh server with no users yet and auth not enforced: allow the
		// bootstrap publish. Once the first user registers, keys are required.
		return nil, true
	}
	// A configured static key (NILPKG_API_KEY) acts as an admin
	// credential independent of registered accounts.
	if s.config.APIKey != "" && key != "" &&
		subtle.ConstantTimeCompare([]byte(s.config.APIKey), []byte(key)) == 1 {
		return &User{Username: "api-key", IsAdmin: true}, true
	}
	user, ok := s.storage.UserForAPIKey(key)
	if !ok {
		return nil, false
	}
	return user, true
}

// canModifyPackage reports whether user may publish over or delete the
// package name: the name's owner and admins may; everyone else may not.
// Unowned names (bootstrap-published) may be modified by anyone who is
// authenticated at all — the first registered publisher claims them.
func (s *Server) canModifyPackage(user *User, name string) bool {
	owner, owned := s.storage.PackageOwner(name)
	if !owned || owner == "" {
		return true
	}
	if user == nil {
		return false
	}
	return user.Username == owner || user.IsAdmin
}

func validPackageName(name string) bool {
	return safeNamePattern.MatchString(name)
}

func newAPIKey() (string, error) {
	var buf [32]byte
	if _, err := rand.Read(buf[:]); err != nil {
		return "", err
	}
	return "nil_" + hex.EncodeToString(buf[:]), nil
}

func newSalt() string {
	var buf [16]byte
	if _, err := rand.Read(buf[:]); err != nil {
		// Fall back to a time-based salt rather than failing registration;
		// uniqueness still holds and the hash remains salted.
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(buf[:])
}

func hashPassword(salt, password string) string {
	sum := sha256.Sum256([]byte(salt + "\x00" + password))
	return hex.EncodeToString(sum[:])
}

func (s *Server) handleWebUI(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Write([]byte(webUITemplate))
}

// --- Helpers ---

func (s *Server) jsonResponse(w http.ResponseWriter, status int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(data)
}

func (s *Server) errorResponse(w http.ResponseWriter, status int, message string) {
	s.jsonResponse(w, status, &APIError{
		Code:    status,
		Message: message,
	})
}

func splitPath(path string) []string {
	var parts []string
	current := ""
	for _, ch := range path {
		if ch == '/' {
			if current != "" {
				parts = append(parts, current)
				current = ""
			}
		} else {
			current += string(ch)
		}
	}
	if current != "" {
		parts = append(parts, current)
	}
	return parts
}

const webUITemplate = `<!DOCTYPE html>
<html lang="bn">
<head>
    <meta charset="UTF-8">
    <meta name="viewport" content="width=device-width, initial-scale=1.0">
    <title>Nilang Package Registry</title>
    <style>
        * { margin: 0; padding: 0; box-sizing: border-box; }
        body { font-family: 'Segoe UI', system-ui, sans-serif; background: #0a0a0f; color: #e0e0e0; }
        .container { max-width: 1200px; margin: 0 auto; padding: 2rem; }
        header { text-align: center; padding: 3rem 0; border-bottom: 1px solid #1a1a2e; }
        h1 { font-size: 2.5rem; color: #00d4ff; margin-bottom: 0.5rem; }
        .subtitle { color: #888; font-size: 1.1rem; }
        .search-box { margin: 2rem 0; text-align: center; }
        .search-box input { width: 60%; padding: 12px 20px; font-size: 1rem; border: 2px solid #1a1a2e; border-radius: 8px; background: #111; color: #fff; }
        .search-box input:focus { outline: none; border-color: #00d4ff; }
        .stats { display: flex; gap: 2rem; justify-content: center; margin: 2rem 0; }
        .stat-card { background: #111; padding: 1.5rem 2rem; border-radius: 12px; text-align: center; border: 1px solid #1a1a2e; }
        .stat-card .number { font-size: 2rem; color: #00d4ff; font-weight: bold; }
        .stat-card .label { color: #888; margin-top: 0.5rem; }
        .packages { margin-top: 2rem; }
        .package-card { background: #111; padding: 1.5rem; border-radius: 12px; margin-bottom: 1rem; border: 1px solid #1a1a2e; }
        .package-card:hover { border-color: #00d4ff; }
        .package-name { font-size: 1.2rem; color: #00d4ff; }
        .package-version { color: #888; margin-left: 0.5rem; }
        .package-desc { color: #aaa; margin-top: 0.5rem; }
        .package-meta { color: #666; margin-top: 0.5rem; font-size: 0.9rem; }
        footer { text-align: center; padding: 2rem; color: #666; border-top: 1px solid #1a1a2e; margin-top: 3rem; }
    </style>
</head>
<body>
    <div class="container">
        <header>
            <h1>📦 Nilang Registry</h1>
            <p class="subtitle">নীলাং প্যাকেজ রেজিস্ট্রি • Alap Framework • Onuron OS</p>
        </header>

        <div class="search-box">
            <input type="text" id="search" placeholder="প্যাকেজ খুঁজুন... (Enter চাপুন)" onkeypress="handleSearch(event)">
        </div>

        <div class="stats" id="stats">
            <div class="stat-card">
                <div class="number" id="total-packages">-</div>
                <div class="label">মোট প্যাকেজ</div>
            </div>
            <div class="stat-card">
                <div class="number" id="total-downloads">-</div>
                <div class="label">মোট ডাউনলোড</div>
            </div>
            <div class="stat-card">
                <div class="number" id="total-authors">-</div>
                <div class="label">মোট লেখক</div>
            </div>
        </div>

        <div class="packages" id="packages">
            <p style="text-align: center; color: #666;">লোড হচ্ছে...</p>
        </div>

        <footer>
            <p>Nilang Registry v0.1.0 • Powered by Onuron OS</p>
            <p>© 2026 Joysriram Sarkar</p>
        </footer>
    </div>

    <script>
        function escapeHTML(value) {
            return String(value == null ? '' : value).replace(/[&<>"']/g, function (ch) {
                return { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[ch];
            });
        }

        async function loadStats() {
            try {
                const res = await fetch('/api/v1/packages/stats');
                const stats = await res.json();
                document.getElementById('total-packages').textContent = stats.total_packages;
                document.getElementById('total-downloads').textContent = stats.total_downloads;
                document.getElementById('total-authors').textContent = stats.total_authors;
            } catch (e) { console.error(e); }
        }

        async function loadPackages(query = '') {
            try {
                let url = '/api/v1/packages';
                if (query) url = '/api/v1/packages/search?q=' + encodeURIComponent(query);

                const res = await fetch(url);
                const data = await res.json();
                const packages = data.packages || [];

                const container = document.getElementById('packages');
                if (packages.length === 0) {
                    container.innerHTML = '<p style="text-align: center; color: #666;">কোনো প্যাকেজ পাওয়া যায়নি</p>';
                    return;
                }

                container.innerHTML = packages.map(function(pkg) {
                    return '<div class="package-card">' +
                        '<span class="package-name">' + escapeHTML(pkg.name) + '</span>' +
                        '<span class="package-version">v' + escapeHTML(pkg.version) + '</span>' +
                        '<div class="package-desc">' + escapeHTML(pkg.description || 'No description') + '</div>' +
                        '<div class="package-meta">' +
                            'লেখক: ' + escapeHTML(pkg.author) + ' | ডাউনলোড: ' + escapeHTML(pkg.downloads) + ' | টার্গেট: ' + escapeHTML((pkg.targets || []).join(', ')) +
                        '</div>' +
                    '</div>';
                }).join('');
            } catch (e) { console.error(e); }
        }

        function handleSearch(event) {
            if (event.key === 'Enter') {
                const query = event.target.value;
                loadPackages(query);
            }
        }

        loadStats();
        loadPackages();
    </script>
</body>
</html>`
