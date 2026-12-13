package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"time"
)

// apiClient 只依赖 HTTP cookie jar 与 CSRF 令牌，模拟真实浏览器会话。
type apiClient struct {
	base string
	http *http.Client
	csrf string
}

func newAPIClient(base string) (*apiClient, error) {
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	return &apiClient{
		base: base,
		http: &http.Client{
			Jar: jar,
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		},
	}, nil
}

// response 是统一读取的结果：状态码、解析后的 JSON 与耗时。
type response struct {
	Status       int
	Body         map[string]any
	Raw          []byte
	Elapsed      time.Duration
	Err          error
	sceneVersion string
}

func (r *response) data() map[string]any {
	if r.Body == nil {
		return nil
	}
	return asMap(r.Body["data"])
}

func (r *response) errorInfo() (string, string) {
	if r.Body == nil {
		return "", ""
	}
	errDoc := asMap(r.Body["error"])
	if errDoc == nil {
		return "", ""
	}
	return parseString(errDoc["code"]), parseString(errDoc["message"])
}

func (r *response) ok() bool { return r.Err == nil && r.Status >= 200 && r.Status < 300 }

func (c *apiClient) call(ctx context.Context, method, path string, body any, timeout time.Duration) *response {
	var reader io.Reader
	if body != nil {
		payload, err := json.Marshal(body)
		if err != nil {
			return &response{Err: err}
		}
		reader = bytes.NewReader(payload)
	}
	request, err := http.NewRequestWithContext(ctx, method, c.base+"/api/v1"+path, reader)
	if err != nil {
		return &response{Err: err}
	}
	request.Header.Set("Origin", c.base)
	request.Header.Set("Accept", "application/json")
	if body != nil {
		request.Header.Set("Content-Type", "application/json")
		if c.csrf != "" {
			request.Header.Set("X-CSRF-Token", c.csrf)
		}
	}
	return c.execute(request, timeout)
}

func (c *apiClient) execute(request *http.Request, timeout time.Duration) *response {
	started := time.Now()
	ctx, cancel := context.WithTimeout(request.Context(), timeout)
	defer cancel()
	request = request.WithContext(ctx)
	resp, err := c.http.Do(request)
	result := &response{Elapsed: time.Since(started)}
	if err != nil {
		result.Err = err
		return result
	}
	defer resp.Body.Close()
	result.Status = resp.StatusCode
	result.sceneVersion = resp.Header.Get("X-Scene-Version")
	raw, readErr := io.ReadAll(io.LimitReader(resp.Body, 16<<20))
	if readErr != nil {
		result.Err = readErr
		return result
	}
	result.Raw = raw
	if len(raw) > 0 {
		var payload map[string]any
		if json.Unmarshal(raw, &payload) == nil {
			result.Body = payload
		}
	}
	return result
}

// upload 用 multipart/form-data 上传真实 MGP（字段 mode 可重复，MGP 只接受 mode）。
func (c *apiClient) upload(ctx context.Context, path, filename string, data []byte, fields map[string]string, timeout time.Duration) *response {
	var buffer bytes.Buffer
	writer := multipart.NewWriter(&buffer)
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			return &response{Err: err}
		}
	}
	part, err := writer.CreateFormFile("file", filename)
	if err != nil {
		return &response{Err: err}
	}
	if _, err = part.Write(data); err != nil {
		return &response{Err: err}
	}
	if err = writer.Close(); err != nil {
		return &response{Err: err}
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/api/v1"+path, &buffer)
	if err != nil {
		return &response{Err: err}
	}
	request.Header.Set("Origin", c.base)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	if c.csrf != "" {
		request.Header.Set("X-CSRF-Token", c.csrf)
	}
	return c.execute(request, timeout)
}

// requestGet 用于运行态 GET 请求（不带 JSON body，但仍携带会话 cookie）。
func (c *apiClient) get(ctx context.Context, path string, timeout time.Duration) *response {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.base+"/api/v1"+path, nil)
	if err != nil {
		return &response{Err: err}
	}
	request.Header.Set("Origin", c.base)
	request.Header.Set("Accept", "application/json")
	return c.execute(request, timeout)
}

// withQuery 拼接查询参数，避免手写 URL。
func withQuery(path string, key, value string) string {
	return path + "?" + url.Values{key: []string{value}}.Encode()
}

func baseURL(listen string) string {
	return "http://" + listen
}

func describeTransportError(err error) string {
	if err == nil {
		return ""
	}
	return fmt.Sprint(err)
}
