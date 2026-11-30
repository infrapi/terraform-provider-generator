package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"

	"github.com/infrapi/lib/pkg/api"
	libclient "github.com/infrapi/lib/pkg/client"
)

// Client calls an InfraPI API through lib's client (TLS, retries of the
// idempotent requests on a 429 or a 5xx): its base URL, and the roots of
// its groups by their key (Resource.API).
type Client struct {
	// Roots are the groups' roots, by key: compute: /apis/compute.infrapi.io/v1.
	// A Provider's Discover may set them.
	Roots   map[string]string
	url     string
	product string
	http    *libclient.Client
}

// Connection is how a client reaches the API: its URL, the token, the
// User-Agent sent, and the CA its certificate is checked against (PEM,
// CACert winning over CACertFile; the system's when neither is set).
// Product names the API in errors, Kayra.
type Connection struct {
	URL, Token, UserAgent string
	CACert                []byte
	CACertFile            string
	Product               string
	Roots                 map[string]string
}

// ErrNotFound is a 404: the object is gone.
var ErrNotFound = errors.New("not found")

// Problem is an API's error, a problem document (RFC 9457).
type Problem struct {
	Status   int    `json:"status"`
	Title    string `json:"title"`
	Detail   string `json:"detail"`
	Solution string `json:"solution"`
}

// APIError is an answer of the API's other than a success.
type APIError struct {
	Product      string
	Method, Path string
	Problem      Problem
}

func (e *APIError) Error() string {
	msg := fmt.Sprintf("%s %s: %d", e.Method, e.Path, e.Problem.Status)
	if e.Problem.Title != "" {
		msg += " " + e.Problem.Title
	}
	if e.Problem.Detail != "" {
		msg += ": " + e.Problem.Detail
	}
	if e.Problem.Solution != "" {
		msg += " (" + e.Problem.Solution + ")"
	}
	return msg
}

// Is makes a 404 ErrNotFound.
func (e *APIError) Is(target error) bool {
	return target == ErrNotFound && e.Problem.Status == http.StatusNotFound
}

// NewClient is a client of conn.URL.
func NewClient(conn Connection) (*Client, error) {
	u, err := url.Parse(conn.URL)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("url %q: an http or https URL, like https://compute.example.com", conn.URL)
	}
	// every request is a full URL (NewRequest): Server and API, which
	// lib's client requires, build no path here
	lc, err := libclient.NewClient(&libclient.ClientOptions{
		Server:        u.Host,
		API:           api.Group{Name: "system.infrapi.io", Version: "v1"},
		Token:         conn.Token,
		UserAgent:     conn.UserAgent,
		CACertContent: conn.CACert,
		CACertPath:    conn.CACertFile,
	})
	if err != nil {
		return nil, err
	}
	product := conn.Product
	if product == "" {
		product = "the API"
	}
	roots := map[string]string{}
	for k, v := range conn.Roots {
		roots[k] = v
	}
	return &Client{Roots: roots, url: strings.TrimRight(conn.URL, "/"), product: product, http: lc}, nil
}

// URL is the API's base URL, without a trailing /.
func (c *Client) URL() string { return c.url }

var param = regexp.MustCompile(`\{([^}]+)\}`)

// Path is the path of tmpl under the root of group, its {attr} replaced by
// the values in attrs, each escaped.
func (c *Client) Path(group, tmpl string, attrs map[string]string) (string, error) {
	root, ok := c.Roots[group]
	if !ok {
		return "", fmt.Errorf("no root for the %s API", group)
	}
	var missing error
	p := param.ReplaceAllStringFunc(tmpl, func(m string) string {
		v := attrs[m[1:len(m)-1]]
		if v == "" {
			missing = fmt.Errorf("%s: %s is not known", tmpl, m)
		}
		return url.PathEscape(v)
	})
	return root + p, missing
}

// Do sends a request to path, under the URL: in is its JSON body, out
// decodes the answer's. An answer of 300 or more is an *APIError.
func (c *Client) Do(ctx context.Context, method, path string, in, out any) error {
	req := c.http.NewRequest(ctx)
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return err
		}
		req.SetBody(data)
	}
	send := map[string]func(string) (*libclient.Response, error){
		http.MethodGet: req.Get, http.MethodPost: req.Post, http.MethodPut: req.Put,
		http.MethodPatch: req.Patch, http.MethodDelete: req.Delete,
	}[method]
	if send == nil {
		return fmt.Errorf("%s %s: method not supported", method, path)
	}
	resp, err := send(c.url + path)
	if err != nil {
		return err
	}
	data := resp.Body
	if resp.Code >= 300 {
		e := &APIError{Product: c.product, Method: method, Path: path, Problem: Problem{Status: resp.Code}}
		if json.Unmarshal(data, &e.Problem) != nil || e.Problem.Title == "" && e.Problem.Detail == "" {
			e.Problem.Status, e.Problem.Title = resp.Code, http.StatusText(resp.Code)
			e.Problem.Detail = strings.TrimSpace(string(data))
		}
		if e.Problem.Status == 0 {
			e.Problem.Status = resp.Code
		}
		return e
	}
	if out == nil || len(bytes.TrimSpace(data)) == 0 {
		return nil
	}
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s %s: decoding the answer: %w", method, path, err)
	}
	return nil
}
