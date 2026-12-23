package repository

import (
	"bytes"
	"context"
	"crypto/pbkdf2"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/vscoder-loong/PDMix/internal/schema"
)

const apiPath = "/api/v1/repository"

type Connection struct {
	Endpoint string `json:"endpoint"`
	User     string `json:"user"`
	Password string `json:"password"`
}

type credentials struct {
	Role Role   `json:"role"`
	Salt []byte `json:"salt"`
	Key  []byte `json:"key"`
}

const userIndex = ".schemastudio-users.json"

func SetUser(dir, username, password string, role Role) error {
	if _, err := load(dir); err != nil {
		return err
	}
	if !validBranch(username) || strings.Contains(username, ":") || len(password) < 12 || len(password) > 4096 || !role.permits("catalog") {
		return fmt.Errorf("请指定有效账号、至少 12 字节的密码和 Read、Submit、Write 或 Full 权限")
	}
	f, err := os.OpenFile(filepath.Join(dir, ".schemastudio-users.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	path := filepath.Join(dir, userIndex)
	users, err := loadUsers(dir)
	if errors.Is(err, os.ErrNotExist) {
		users = map[string]credentials{}
	} else if err != nil {
		return err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return err
	}
	secret, err := derivePassword(password, salt)
	if err != nil {
		return err
	}
	users[username] = credentials{Role: role, Salt: salt, Key: secret}
	data, err := json.Marshal(users)
	if err != nil {
		return err
	}
	return replaceFileWithMode(path, data, 0600)
}

func derivePassword(password string, salt []byte) ([]byte, error) {
	return pbkdf2.Key(sha256.New, password, salt, 600000, sha256.Size)
}

func loadUsers(dir string) (map[string]credentials, error) {
	data, err := readFile(filepath.Join(dir, userIndex))
	if err != nil {
		return nil, err
	}
	var accounts map[string]credentials
	if err := json.Unmarshal(data, &accounts); err != nil {
		return nil, err
	}
	if len(accounts) == 0 {
		return nil, fmt.Errorf("远程仓库尚未配置账号")
	}
	return accounts, nil
}

type remoteRequest struct {
	Action Action          `json:"action"`
	Model  json.RawMessage `json:"model,omitempty"`
}

type remoteResponse struct {
	Result Result `json:"result"`
	Error  string `json:"error,omitempty"`
}

type server struct {
	dir string
	// Bound the number of simultaneous password derivations.
	authenticationSlots chan struct{}
}

func Handler(dir string) (http.Handler, error) {
	if _, err := load(dir); err != nil {
		return nil, err
	}
	if _, err := loadUsers(dir); err != nil {
		return nil, err
	}
	return &server{dir: dir, authenticationSlots: make(chan struct{}, 8)}, nil
}

func (s *server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	author, role, found := s.authenticate(w, r)
	if !found {
		return
	}
	if r.URL.Path == apiPath {
		s.api(w, r, author, role)
		return
	}
	s.portal(w, r, author, role)
}

func (s *server) authenticate(w http.ResponseWriter, r *http.Request) (string, Role, bool) {
	author, password, ok := r.BasicAuth()
	if ok && len(author) <= 80 && len(password) <= 4096 {
		select {
		case s.authenticationSlots <- struct{}{}:
			defer func() { <-s.authenticationSlots }()
		default:
			http.Error(w, "登录请求繁忙", http.StatusServiceUnavailable)
			return "", "", false
		}
		users, err := loadUsers(s.dir)
		if err != nil {
			http.Error(w, "无法读取仓库账号", http.StatusServiceUnavailable)
			return "", "", false
		}
		account, exists := users[author]
		if !exists {
			account.Salt = make([]byte, 16)
		}
		key, err := derivePassword(password, account.Salt)
		if exists && err == nil && subtle.ConstantTimeCompare(key, account.Key) == 1 {
			return author, account.Role, true
		}
	}
	w.Header().Set("WWW-Authenticate", `Basic realm="PDMix", charset="UTF-8"`)
	http.Error(w, "请使用仓库账号登录", http.StatusUnauthorized)
	return "", "", false
}

func (s *server) api(w http.ResponseWriter, r *http.Request, author string, role Role) {
	if r.Method != http.MethodPost {
		w.Header().Set("Allow", http.MethodPost)
		http.Error(w, "请使用 POST", http.StatusMethodNotAllowed)
		return
	}
	contentType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if contentType != "application/json" {
		http.Error(w, "请求需要 JSON 格式", http.StatusUnsupportedMediaType)
		return
	}
	var request remoteRequest
	decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, limit+(1<<20)))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&request); err != nil || decoder.Decode(new(any)) != io.EOF {
		writeRemote(w, remoteResponse{Error: "无法读取仓库请求"}, http.StatusBadRequest)
		return
	}
	a := request.Action
	if !role.permits(a.Operation) || a.Operation == "init" {
		writeRemote(w, remoteResponse{Error: ErrPermission.Error()}, http.StatusForbidden)
		return
	}
	a.Path = s.dir
	var model *schema.Model
	if len(request.Model) != 0 {
		decoded, err := schema.Decode(request.Model)
		if err != nil {
			writeRemote(w, remoteResponse{Error: err.Error()}, http.StatusBadRequest)
			return
		}
		model = &decoded
	}
	result, err := run(a, model, author, role)
	if err != nil {
		writeRemote(w, remoteResponse{Error: err.Error()}, http.StatusConflict)
		return
	}
	writeRemote(w, remoteResponse{Result: result}, http.StatusOK)
}

func writeRemote(w http.ResponseWriter, response remoteResponse, status int) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(response)
}

func Endpoint(raw string) (string, error) {
	endpoint, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || endpoint.Hostname() == "" || endpoint.User != nil || (endpoint.Path != "" && endpoint.Path != "/") ||
		endpoint.RawQuery != "" || endpoint.Fragment != "" || endpoint.Opaque != "" {
		return "", fmt.Errorf("请输入仓库服务器根地址")
	}
	if endpoint.Scheme != "https" && !(endpoint.Scheme == "http" && isLoopback(endpoint.Hostname())) {
		return "", fmt.Errorf("远程仓库地址需要 HTTPS，本机可使用 HTTP")
	}
	endpoint.Path, endpoint.RawPath = "", ""
	return endpoint.String(), nil
}

func isLoopback(host string) bool {
	return strings.EqualFold(host, "localhost") || net.ParseIP(host).IsLoopback()
}

var remoteClient = &http.Client{
	Timeout: 15 * time.Second,
	CheckRedirect: func(_ *http.Request, _ []*http.Request) error {
		return http.ErrUseLastResponse
	},
}

func Remote(ctx context.Context, connection Connection, action Action, model *schema.Model) (Result, error) {
	endpoint, err := Endpoint(connection.Endpoint)
	if err != nil {
		return Result{}, err
	}
	action.Path = ""
	request := remoteRequest{Action: action}
	if model != nil {
		request.Model, err = json.Marshal(model)
		if err != nil {
			return Result{}, err
		}
	}
	body, err := json.Marshal(request)
	if err != nil {
		return Result{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint+apiPath, bytes.NewReader(body))
	if err != nil {
		return Result{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetBasicAuth(connection.User, connection.Password)
	resp, err := remoteClient.Do(req)
	if err != nil {
		return Result{}, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusUnauthorized:
		return Result{}, fmt.Errorf("仓库账号或密码错误")
	case http.StatusForbidden:
		return Result{}, ErrPermission
	}
	var response remoteResponse
	err = json.NewDecoder(io.LimitReader(resp.Body, limit+(1<<20))).Decode(&response)
	if err != nil || (resp.StatusCode != http.StatusOK && response.Error == "") {
		return Result{}, fmt.Errorf("仓库服务器返回 HTTP %d", resp.StatusCode)
	}
	if response.Error != "" {
		return Result{}, errors.New(response.Error)
	}
	return response.Result, nil
}

func Listen(dir, address, cert, key string) error {
	host, _, err := net.SplitHostPort(address)
	if err != nil {
		return err
	}
	if (cert == "") != (key == "") || (cert == "" && !isLoopback(host)) {
		return fmt.Errorf("对外监听需要指定 TLS 证书和私钥")
	}
	handler, err := Handler(dir)
	if err != nil {
		return err
	}
	httpServer := &http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second,
		WriteTimeout: 40 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	if cert != "" {
		return httpServer.ListenAndServeTLS(cert, key)
	}
	return httpServer.ListenAndServe()
}
