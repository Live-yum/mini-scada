package transport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/mqtt"
	"mini-scada/internal/secret"
)

// previewMQTTMessages subscribes briefly to the connection topic filters (or an
// explicit override) and returns real messages with candidate JSON field paths.
// It performs no write and creates no points; payload previews are bounded and
// never logged.
func (s *server) previewMQTTMessages(c *gin.Context) {
	x, e := loadConnection(s.db, c.Param("id"))
	if e != nil {
		queryError(c, e)
		return
	}
	if x.Protocol != "mqtt" {
		fail(c, 400, "VALIDATION_ERROR", "仅 MQTT 连接支持消息预览")
		return
	}
	var req struct {
		Topics      []string `json:"topics"`
		MaxMessages int      `json:"maxMessages"`
		WindowMS    int      `json:"windowMs"`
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
	if req.MaxMessages == 0 {
		req.MaxMessages = 10
	}
	if req.WindowMS == 0 {
		req.WindowMS = 5000
	}
	if req.MaxMessages < 1 || req.MaxMessages > mqtt.MaxPreviewMessages || req.WindowMS < 500 || int64(req.WindowMS) > int64(mqtt.MaxPreviewWindow/time.Millisecond) {
		failFields(c, 400, "VALIDATION_ERROR", "预览参数无效", [2]string{"maxMessages", "must be 1..50"}, [2]string{"windowMs", "must be 500..15000"})
		return
	}
	var options mqtt.Options
	if json.Unmarshal(x.Options, &options) != nil {
		fail(c, 500, "INTERNAL_ERROR", "连接配置无效")
		return
	}
	topics := req.Topics
	if len(topics) == 0 {
		rows, e := s.db.QueryContext(c.Request.Context(), "SELECT source_json FROM points WHERE connection_id=? AND archived=0 ORDER BY id LIMIT 100", x.ID)
		if e != nil {
			fail(c, 500, "INTERNAL_ERROR", "读取连接测点失败")
			return
		}
		defer rows.Close()
		seen := map[string]bool{}
		for rows.Next() {
			var sourceJSON string
			if rows.Scan(&sourceJSON) != nil {
				continue
			}
			var source mqtt.Source
			if json.Unmarshal([]byte(sourceJSON), &source) != nil || source.Topic == "" || seen[source.Topic] {
				continue
			}
			seen[source.Topic] = true
			topics = append(topics, source.Topic)
		}
		if len(topics) == 0 {
			fail(c, 409, "CONFLICT", "该连接尚无测点，请先配置 topic 或显式传入 topics 再预览")
			return
		}
	}
	var credentials *mqtt.Credentials
	if x.HasSecret {
		var blob []byte
		if e := s.db.QueryRowContext(c.Request.Context(), "SELECT secret_blob FROM connections WHERE id=?", x.ID).Scan(&blob); e != nil {
			fail(c, 500, "INTERNAL_ERROR", "无法读取凭据")
			return
		}
		box, e := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
		if e != nil {
			fail(c, 503, "KEY_UNAVAILABLE", "主密钥未配置或无效")
			return
		}
		plain, e := box.OpenMQTT(x.ID, blob)
		if e != nil {
			fail(c, 500, "INTERNAL_ERROR", "凭据无法解密")
			return
		}
		credentials = &mqtt.Credentials{Username: plain.Username, Password: plain.Password}
	}
	ctx, cancel := context.WithTimeout(c.Request.Context(), mqtt.MaxPreviewWindow+2*time.Second)
	defer cancel()
	samples, err := mqtt.Preview(ctx, options, credentials, topics, req.MaxMessages, time.Duration(req.WindowMS)*time.Millisecond)
	if err != nil {
		switch {
		case errors.Is(err, context.DeadlineExceeded) || ctx.Err() != nil:
			fail(c, 409, "CONFLICT", "消息预览已取消或超时")
		case strings.Contains(err.Error(), "topic") || strings.Contains(err.Error(), "preview"):
			fail(c, 400, "VALIDATION_ERROR", "预览参数无效")
		default:
			fail(c, 503, "UNAVAILABLE", "MQTT 消息预览失败")
		}
		return
	}
	if samples == nil {
		samples = []mqtt.PreviewSample{}
	}
	ok(c, gin.H{"topics": topics, "samples": samples})
}
