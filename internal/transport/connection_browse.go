package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"strings"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/opcua"
	"mini-scada/internal/secret"
)

// browseJob tracks one in-flight OPC UA browse per connection so the explicit
// cancel endpoint can abort navigation without waiting for its timeout.
type browseJob struct {
	cancel context.CancelFunc
}

func (s *server) browseConnection(c *gin.Context) {
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	if x.Protocol != "opcua" {
		fail(c, 400, "VALIDATION_ERROR", "仅 OPC UA 连接支持浏览")
		return
	}
	var req struct {
		All    bool   `json:"all"`
		NodeID string `json:"nodeId"`
		Depth  int    `json:"depth"`
		Limit  int    `json:"limit"`
	}
	raw, e := io.ReadAll(io.LimitReader(c.Request.Body, 8192))
	if e != nil {
		fail(c, 400, "VALIDATION_ERROR", "请求内容无效")
		return
	}
	if len(bytes.TrimSpace(raw)) > 0 && decodeStrict(raw, &req) != nil {
		fail(c, 400, "VALIDATION_ERROR", "请求内容无效")
		return
	}
	if req.Depth == 0 {
		req.Depth = 2
	}
	if req.Limit == 0 {
		req.Limit = 200
	}
	if req.Depth < 1 || req.Depth > 5 || req.Limit < 1 || req.Limit > 500 {
		failFields(c, 400, "VALIDATION_ERROR", "浏览深度或数量无效", [2]string{"depth", "must be 1..5"}, [2]string{"limit", "must be 1..500"})
		return
	}
	var options opcua.Options
	if json.Unmarshal(x.Options, &options) != nil {
		fail(c, 500, "INTERNAL_ERROR", "连接配置无效")
		return
	}
	var credentials *opcua.Credentials
	if x.HasSecret {
		var blob []byte
		if e := s.db.QueryRowContext(c.Request.Context(), `SELECT secret_blob FROM connections WHERE id=?`, x.ID).Scan(&blob); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "无法读取凭据")
			return
		}
		box, e := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
		if e != nil {
			fail(c, 503, "KEY_UNAVAILABLE", "主密钥未配置或无效")
			return
		}
		plain, e := box.OpenOPCUA(x.ID, blob)
		if e != nil {
			fail(c, 500, "INTERNAL_ERROR", "凭据无法解密")
			return
		}
		credentials = &opcua.Credentials{Username: plain.Username, Password: plain.Password, ClientKeyPEM: plain.ClientKey}
	}
	ctx, cancel := context.WithCancel(c.Request.Context())
	job := &browseJob{cancel: cancel}
	s.browseMu.Lock()
	if s.browseCancels == nil {
		s.browseCancels = map[string]*browseJob{}
	}
	if old := s.browseCancels[x.ID]; old != nil {
		old.cancel()
	}
	s.browseCancels[x.ID] = job
	s.browseMu.Unlock()
	defer func() {
		cancel()
		s.browseMu.Lock()
		if s.browseCancels[x.ID] == job {
			delete(s.browseCancels, x.ID)
		}
		s.browseMu.Unlock()
	}()
	var nodes []opcua.BrowseNode
	var truncated bool
	var err error
	if req.All {
		nodes, truncated, err = opcua.BrowseVariables(ctx, options, credentials, req.NodeID)
	} else {
		nodes, truncated, err = opcua.BrowseWithCredentials(ctx, options, credentials, req.NodeID, req.Depth, req.Limit)
	}
	if err != nil {
		if ctx.Err() != nil && c.Request.Context().Err() == nil {
			fail(c, 409, "CONFLICT", "浏览已取消")
			return
		}
		if strings.Contains(err.Error(), "invalid root node id") || strings.Contains(err.Error(), "browse depth") || strings.Contains(err.Error(), "browse limit") {
			fail(c, 400, "VALIDATION_ERROR", "浏览参数无效")
			return
		}
		fail(c, 503, "UNAVAILABLE", "OPC UA 浏览失败")
		return
	}
	ok(c, gin.H{"nodes": nodes, "truncated": truncated, "root": rootOrDefault(req.NodeID)})
}

func rootOrDefault(root string) string {
	if root == "" {
		return "i=85"
	}
	return root
}

func (s *server) cancelConnectionBrowse(c *gin.Context) {
	id := c.Param("id")
	s.browseMu.Lock()
	job := s.browseCancels[id]
	if job != nil {
		delete(s.browseCancels, id)
	}
	s.browseMu.Unlock()
	if job == nil {
		ok(c, gin.H{"cancelled": false})
		return
	}
	job.cancel()
	ok(c, gin.H{"cancelled": true})
}
