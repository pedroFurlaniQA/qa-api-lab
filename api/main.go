// Package main is a small mock inspired by the public Device Cloud REST API docs
// (/user/auth, /device, /group). It exists only as a system-under-test for QA practice.
package main

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Device struct {
	ID             string    `json:"id"`
	Hostname       string    `json:"hostname"`
	SerialNumber   string    `json:"serial_number"`
	Model          string    `json:"model"`
	Version        string    `json:"version"`
	DeviceStatus   string    `json:"device_status"`
	LastConnection time.Time `json:"last_connection"`
	IPv4           string    `json:"ipv4"`
	Site           string    `json:"site"`
	company        string
}

type Group struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	AccessLevel string `json:"access_level"`
	company     string
}

type user struct {
	email, password, company string
}

type Store struct {
	mu       sync.RWMutex
	users    map[string]user   // email -> user
	sessions map[string]string // token -> company
	devices  map[string]*Device
	groups   map[string]*Group
}

func newID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func NewStore() *Store {
	s := &Store{
		users: map[string]user{
			"qa@acme.com":   {"qa@acme.com", "acme-pass", "acme"},
			"qa@globex.com": {"qa@globex.com", "globex-pass", "globex"},
		},
		sessions: map[string]string{},
		devices:  map[string]*Device{},
		groups:   map[string]*Group{},
	}
	models := []string{"EdgeNode B100", "EdgeNode A200", "EdgeNode D48", "EdgeNode C10"}
	now := time.Now().UTC()
	for i := 1; i <= 45; i++ {
		company := "acme"
		if i > 30 {
			company = "globex"
		}
		status := "online"
		last := now
		if i%4 == 0 {
			status = "offline"
			last = now.Add(-time.Duration(i) * time.Hour)
		}
		d := &Device{
			ID: newID(), Hostname: company + "-ng-" + strconv.Itoa(i), SerialNumber: "SN" + strconv.Itoa(100000+i),
			Model: models[i%len(models)], Version: "6.0." + strconv.Itoa(i%5), DeviceStatus: status,
			LastConnection: last, IPv4: "10.0." + strconv.Itoa(i/10) + "." + strconv.Itoa(i), Site: company + "-dc1", company: company,
		}
		s.devices[d.ID] = d
	}
	return s
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	if v != nil {
		_ = json.NewEncoder(w).Encode(v)
	}
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]string{"error": msg})
}

// auth returns the caller's company or writes 401.
func (s *Store) auth(w http.ResponseWriter, r *http.Request) (string, bool) {
	token := ""
	if h := r.Header.Get("Authorization"); strings.HasPrefix(h, "Bearer ") {
		token = strings.TrimPrefix(h, "Bearer ")
	} else if c, err := r.Cookie("session"); err == nil {
		token = c.Value
	}
	s.mu.RLock()
	company, ok := s.sessions[token]
	s.mu.RUnlock()
	if token == "" || !ok {
		writeErr(w, http.StatusUnauthorized, "authentication required")
		return "", false
	}
	return company, true
}

func (s *Store) login(w http.ResponseWriter, r *http.Request) {
	var body struct{ Email, Password string }
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON")
		return
	}
	u, ok := s.users[strings.ToLower(body.Email)]
	if !ok || u.password != body.Password {
		writeErr(w, http.StatusUnauthorized, "invalid credentials")
		return
	}
	token := newID() + newID()
	s.mu.Lock()
	s.sessions[token] = u.company
	s.mu.Unlock()
	http.SetCookie(w, &http.Cookie{Name: "session", Value: token, HttpOnly: true, Path: "/"})
	writeJSON(w, http.StatusOK, map[string]string{"token": token})
}

// parsePaging validates limit (1..100, default 20) and offset (>=0, default 0).
func parsePaging(q map[string][]string) (limit, offset int, errMsg string) {
	limit, offset = 20, 0
	if v := first(q, "limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return 0, 0, "limit must be an integer between 1 and 100"
		}
		limit = n
	}
	if v := first(q, "offset"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return 0, 0, "offset must be a non-negative integer"
		}
		offset = n
	}
	return limit, offset, ""
}

func first(q map[string][]string, k string) string {
	if v := q[k]; len(v) > 0 {
		return v[0]
	}
	return ""
}

func (s *Store) listDevices(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	q := r.URL.Query()
	limit, offset, msg := parsePaging(q)
	if msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	search := strings.ToLower(q.Get("search"))
	sortBy := q.Get("sort_by")
	if sortBy == "" {
		sortBy = "hostname"
	}
	if sortBy != "hostname" && sortBy != "last_connection" {
		writeErr(w, http.StatusBadRequest, "sort_by must be hostname or last_connection")
		return
	}

	s.mu.RLock()
	list := []Device{}
	for _, d := range s.devices {
		if d.company == company && (search == "" || strings.Contains(strings.ToLower(d.Hostname), search)) {
			list = append(list, *d)
		}
	}
	s.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool {
		if sortBy == "last_connection" {
			return list[i].LastConnection.After(list[j].LastConnection)
		}
		return list[i].Hostname < list[j].Hostname
	})
	total := len(list)
	end := min(offset+limit, total)
	page := []Device{}
	if offset < total {
		page = list[offset:end]
	}
	writeJSON(w, http.StatusOK, map[string]any{"count": total, "list": page})
}

func (s *Store) getDevice(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.mu.RLock()
	d, found := s.devices[r.PathValue("id")]
	s.mu.RUnlock()
	// 404 (not 403) for other tenants' devices: don't leak that the ID exists.
	if !found || d.company != company {
		writeErr(w, http.StatusNotFound, "device not found")
		return
	}
	writeJSON(w, http.StatusOK, d)
}

var validAccess = map[string]bool{"1": true, "2": true, "3": true}

func decodeGroup(w http.ResponseWriter, r *http.Request) (name, access string, ok bool) {
	var body struct {
		Name        *string `json:"name"`
		AccessLevel *string `json:"access_level"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		writeErr(w, http.StatusBadRequest, "invalid JSON body")
		return "", "", false
	}
	if body.Name == nil || body.AccessLevel == nil {
		writeErr(w, http.StatusUnprocessableEntity, "name and access_level are required")
		return "", "", false
	}
	n := strings.TrimSpace(*body.Name)
	if len(n) < 1 || len(n) > 64 {
		writeErr(w, http.StatusUnprocessableEntity, "name must have 1 to 64 characters")
		return "", "", false
	}
	if !validAccess[*body.AccessLevel] {
		writeErr(w, http.StatusUnprocessableEntity, "access_level must be 1, 2 or 3")
		return "", "", false
	}
	return n, *body.AccessLevel, true
}

// nameTaken must be called with the lock held.
func (s *Store) nameTaken(company, name, exceptID string) bool {
	for _, g := range s.groups {
		if g.company == company && g.ID != exceptID && strings.EqualFold(g.Name, name) {
			return true
		}
	}
	return false
}

func (s *Store) listGroups(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.mu.RLock()
	list := []Group{}
	for _, g := range s.groups {
		if g.company == company {
			list = append(list, *g)
		}
	}
	s.mu.RUnlock()
	sort.Slice(list, func(i, j int) bool { return list[i].Name < list[j].Name })
	writeJSON(w, http.StatusOK, map[string]any{"count": len(list), "list": list})
}

func (s *Store) createGroup(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	name, access, ok := decodeGroup(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.nameTaken(company, name, "") {
		writeErr(w, http.StatusConflict, "group name already exists")
		return
	}
	g := &Group{ID: newID(), Name: name, AccessLevel: access, company: company}
	s.groups[g.ID] = g
	w.Header().Set("Location", "/group/"+g.ID)
	writeJSON(w, http.StatusCreated, g)
}

func (s *Store) groupByID(w http.ResponseWriter, r *http.Request, company string) (*Group, bool) {
	g, found := s.groups[r.PathValue("id")]
	if !found || g.company != company {
		writeErr(w, http.StatusNotFound, "group not found")
		return nil, false
	}
	return g, true
}

func (s *Store) getGroup(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	if g, ok := s.groupByID(w, r, company); ok {
		writeJSON(w, http.StatusOK, g)
	}
}

func (s *Store) updateGroup(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	name, access, ok := decodeGroup(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, ok := s.groupByID(w, r, company)
	if !ok {
		return
	}
	if s.nameTaken(company, name, g.ID) {
		writeErr(w, http.StatusConflict, "group name already exists")
		return
	}
	g.Name, g.AccessLevel = name, access
	writeJSON(w, http.StatusOK, g)
}

func (s *Store) deleteGroup(w http.ResponseWriter, r *http.Request) {
	company, ok := s.auth(w, r)
	if !ok {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if g, ok := s.groupByID(w, r, company); ok {
		delete(s.groups, g.ID)
		w.WriteHeader(http.StatusNoContent)
	}
}

func NewRouter(s *Store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	})
	mux.HandleFunc("POST /user/auth", s.login)
	mux.HandleFunc("GET /device", s.listDevices)
	mux.HandleFunc("GET /device/{id}", s.getDevice)
	mux.HandleFunc("GET /group", s.listGroups)
	mux.HandleFunc("POST /group", s.createGroup)
	mux.HandleFunc("GET /group/{id}", s.getGroup)
	mux.HandleFunc("PUT /group/{id}", s.updateGroup)
	mux.HandleFunc("DELETE /group/{id}", s.deleteGroup)
	return mux
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}
	// Localhost only by default (avoids exposing the mock and the Windows Firewall prompt).
	// The Docker image sets HOST=0.0.0.0 so port mapping works.
	host := os.Getenv("HOST")
	if host == "" {
		host = "127.0.0.1"
	}
	addr := host + ":" + port
	log.Printf("device-cloud-mock listening on %s", addr)
	log.Fatal(http.ListenAndServe(addr, NewRouter(NewStore())))
}
