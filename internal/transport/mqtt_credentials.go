package transport

import (
	"encoding/json"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"mini-scada/drivers/httpjson"
	"mini-scada/drivers/mqtt"
	"mini-scada/drivers/opcua"
	"mini-scada/internal/secret"
)

// updateConnectionCredentials stores or clears write-only credentials for MQTT
// or HTTP. Plaintext is never returned; changes are restricted to stopped
// connections and bound to the expected version.
func (s *server) updateMQTTCredentials(c *gin.Context) {
	var req struct {
		ExpectedVersion          int    `json:"expectedVersion"`
		Action                   string `json:"action"`
		Username                 string `json:"username"`
		Password                 string `json:"password"`
		Token                    string `json:"token"`
		Mode                     string `json:"mode"`
		ClientKey                string `json:"clientKey"`
		AllowUnencryptedPassword bool   `json:"allowUnencryptedPassword"`
	}
	if !readPatch(c, &req) {
		return
	}
	if req.ExpectedVersion < 1 || (req.Action != "replace" && req.Action != "clear") {
		fail(c, 400, "VALIDATION_ERROR", "凭据操作无效")
		return
	}
	s.lifecycleMu.Lock()
	defer s.lifecycleMu.Unlock()
	x, err := loadConnection(s.db, c.Param("id"))
	if err != nil {
		queryError(c, err)
		return
	}
	if x.Version != req.ExpectedVersion {
		fail(c, 409, "CONFLICT", "连接已被修改")
		return
	}
	if x.Enabled {
		fail(c, 400, "VALIDATION_ERROR", "仅支持为已停止的连接修改凭据")
		return
	}
	var sealed []byte
	optionsJSON := ""
	var unsupported bool
	switch x.Protocol {
	case "mqtt":
		if req.Action == "replace" {
			var options mqtt.Options
			if json.Unmarshal(x.Options, &options) != nil || !strings.HasPrefix(options.Broker, "ssl://") {
				fail(c, 400, "VALIDATION_ERROR", "凭据仅可用于 TLS MQTT 连接")
				return
			}
			if !validCredentialValue(req.Username) || !validCredentialValue(req.Password) {
				fail(c, 400, "VALIDATION_ERROR", "用户名和密码均不能为空且不超过 1024 字节")
				return
			}
			box, err := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
			if err != nil {
				fail(c, 503, "KEY_UNAVAILABLE", "主密钥未配置或无效，无法保存凭据")
				return
			}
			if sealed, err = box.SealMQTT(x.ID, secret.MQTTCredentials{Username: req.Username, Password: req.Password}); err != nil {
				fail(c, 400, "VALIDATION_ERROR", "凭据格式或长度无效")
				return
			}
		}
	case "http":
		var options httpjson.Options
		if json.Unmarshal(x.Options, &options) != nil {
			fail(c, 500, "INTERNAL_ERROR", "连接配置无效")
			return
		}
		// Updating the Bearer/Basic credential never drops the sensitive custom
		// header values stored in the same sealed bundle, and clearing the
		// credential keeps them sealed.
		current := secret.HTTPBundle{}
		if x.HasSecret {
			bundle, ok, e := loadHTTPBundle(c.Request.Context(), s.db, x.ID)
			if e != nil {
				fail(c, 500, "INTERNAL_ERROR", "已保存的 HTTP 凭据无法解密，请重新设置")
				return
			}
			if ok {
				current = bundle
			}
		}
		next := secret.HTTPBundle{Headers: current.Headers}
		if req.Action == "clear" {
			options.AuthMode = "none"
		} else {
			if !strings.HasPrefix(options.URL, "https://") {
				fail(c, 400, "VALIDATION_ERROR", "HTTP 凭据仅可用于 HTTPS 连接")
				return
			}
			credentials := secret.HTTPCredentials{Mode: req.Mode}
			switch req.Mode {
			case "bearer":
				if !validCredentialValue(req.Token) {
					fail(c, 400, "VALIDATION_ERROR", "Bearer 令牌不能为空且不超过 1024 字节")
					return
				}
				credentials.Token = req.Token
			case "basic":
				if !validCredentialValue(req.Username) || !validCredentialValue(req.Password) {
					fail(c, 400, "VALIDATION_ERROR", "用户名和密码均不能为空且不超过 1024 字节")
					return
				}
				credentials.Username, credentials.Password = req.Username, req.Password
			default:
				fail(c, 400, "VALIDATION_ERROR", "认证方式必须是 bearer 或 basic")
				return
			}
			next.Credentials = credentials
			options.AuthMode = req.Mode
		}
		if !next.Empty() {
			box, err := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
			if err != nil {
				fail(c, 503, "KEY_UNAVAILABLE", "主密钥未配置或无效，无法保存凭据")
				return
			}
			if sealed, err = box.SealHTTPBundle(x.ID, next); err != nil {
				fail(c, 400, "VALIDATION_ERROR", "凭据格式或长度无效")
				return
			}
		}
		encoded, err := json.Marshal(options)
		if err != nil {
			fail(c, 500, "INTERNAL_ERROR", "保存凭据失败")
			return
		}
		optionsJSON = string(encoded)
	case "opcua":
		var options opcua.Options
		if json.Unmarshal(x.Options, &options) != nil {
			fail(c, 500, "INTERNAL_ERROR", "连接配置无效")
			return
		}
		if req.Action == "clear" {
			options.AuthMode = "none"
			options.AllowUnencryptedPassword = false
		} else {
			options.AuthMode = req.Mode
			if options.AuthMode == "" {
				options.AuthMode = "username"
			}
			options.AllowUnencryptedPassword = req.AllowUnencryptedPassword
			var ok bool
			sealed, ok = sealOPCIdentity(c, x.ID, options, opcIdentity{req.Username, req.Password, req.ClientKey})
			if !ok {
				return
			}
		}
		encoded, err := json.Marshal(options)
		if err != nil {
			fail(c, 500, "INTERNAL_ERROR", "保存凭据失败")
			return
		}
		optionsJSON = string(encoded)
	default:
		unsupported = true
	}
	if unsupported {
		fail(c, 400, "VALIDATION_ERROR", "仅 MQTT、HTTP 与 OPC UA 连接支持凭据")
		return
	}
	var result interface {
		RowsAffected() (int64, error)
	}
	var execErr error
	if optionsJSON == "" {
		result, execErr = s.db.ExecContext(c.Request.Context(), `UPDATE connections SET secret_blob=?,version=version+1,updated_ms=? WHERE id=? AND version=? AND enabled=0`, sealed, now(), x.ID, req.ExpectedVersion)
	} else {
		result, execErr = s.db.ExecContext(c.Request.Context(), `UPDATE connections SET secret_blob=?,options_json=?,version=version+1,updated_ms=? WHERE id=? AND version=? AND enabled=0`, sealed, optionsJSON, now(), x.ID, req.ExpectedVersion)
	}
	if execErr != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存凭据失败")
		return
	}
	n, err := result.RowsAffected()
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存凭据失败")
		return
	}
	if n != 1 {
		fail(c, 409, "CONFLICT", "连接已被修改或启动")
		return
	}
	ok(c, gin.H{"id": x.ID, "version": x.Version + 1, "hasSecret": len(sealed) > 0})
}

func validCredentialValue(value string) bool {
	return len(value) > 0 && len(value) <= 1024 && utf8.ValidString(value) && !strings.ContainsRune(value, '\x00')
}

type opcIdentity struct {
	Username  string `json:"username"`
	Password  string `json:"password"`
	ClientKey string `json:"clientKey"`
}

func sealOPCIdentity(c *gin.Context, id string, o opcua.Options, identity opcIdentity) ([]byte, bool) {
	if opcua.ValidateOptions(o) != nil {
		fail(c, 400, "VALIDATION_ERROR", "请检查 OPC UA 签名加密配置或明确允许非加密登录")
		return nil, false
	}
	if o.AuthMode == "username" {
		if !validCredentialValue(identity.Username) || !validCredentialValue(identity.Password) {
			fail(c, 400, "VALIDATION_ERROR", "用户名和密码均不能为空且不超过 1024 字节")
			return nil, false
		}
	} else if identity.Username != "" || identity.Password != "" {
		fail(c, 400, "VALIDATION_ERROR", "登录方式与凭据不匹配")
		return nil, false
	}
	if err := opcua.CheckClientKey(o, identity.ClientKey); err != nil {
		fail(c, 400, "VALIDATION_ERROR", "请检查客户端证书与私钥是否匹配")
		return nil, false
	}
	box, err := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
	if err != nil {
		fail(c, 503, "KEY_UNAVAILABLE", "服务端未配置有效主密钥，无法保存登录凭据")
		return nil, false
	}
	sealed, err := box.SealOPCUA(id, secret.OPCUACredentials{Username: identity.Username, Password: identity.Password, ClientKey: identity.ClientKey})
	if err != nil {
		fail(c, 400, "VALIDATION_ERROR", "凭据格式或长度无效")
		return nil, false
	}
	return sealed, true
}
