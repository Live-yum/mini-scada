package transport

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/historian"
)

// systemSettingsDoc is the persisted, validated system configuration. Only
// values the backend can actually enforce are accepted; anything else would be
// a lie in the UI.
type systemSettingsDoc struct {
	Timezone                string         `json:"timezone"`
	HistoryRetentionDays    int            `json:"historyRetentionDays"`
	IoTDB                   *iotdbSettings `json:"iotdb,omitempty"`
	IoTDBPasswordCiphertext string         `json:"iotdbPasswordCiphertext,omitempty"`
	ImportLimits            *importLimits  `json:"importLimits,omitempty"`
}

const settingsKey = "system"

func defaultSystemSettings() systemSettingsDoc {
	return systemSettingsDoc{Timezone: "Asia/Shanghai", HistoryRetentionDays: 365}
}

// validateSystemSettings rejects unknown time zones, out-of-range retention and
// unsupported fields before anything is written.
func validateSystemSettings(doc systemSettingsDoc) error {
	if doc.Timezone == "" || len(doc.Timezone) > 64 || strings.ContainsAny(doc.Timezone, "\x00\r\n ") {
		return errors.New("时区无效")
	}
	if _, err := time.LoadLocation(doc.Timezone); err != nil {
		return errors.New("时区无效")
	}
	if doc.HistoryRetentionDays < 1 || doc.HistoryRetentionDays > 36500 {
		return errors.New("历史保留天数必须为 1 至 36500")
	}
	if doc.IoTDB != nil {
		if err := validateIoTDBSettings(*doc.IoTDB); err != nil {
			return err
		}
	}
	if doc.ImportLimits != nil {
		if err := validateImportLimits(*doc.ImportLimits); err != nil {
			return err
		}
	}
	if len(doc.IoTDBPasswordCiphertext) > 64<<10 {
		return errors.New("IoTDB 密码密文过大")
	}
	return nil
}

// loadSystemSettings returns the stored document (or defaults) and its version.
func loadSystemSettings(ctx context.Context, db *sql.DB) (systemSettingsDoc, int, error) {
	var raw string
	var version int
	err := db.QueryRowContext(ctx, `SELECT value_json,version FROM settings WHERE key=?`, settingsKey).Scan(&raw, &version)
	if errors.Is(err, sql.ErrNoRows) {
		return defaultSystemSettings(), 0, nil
	}
	if err != nil {
		return systemSettingsDoc{}, 0, err
	}
	doc := defaultSystemSettings()
	if err = json.Unmarshal([]byte(raw), &doc); err != nil {
		return systemSettingsDoc{}, 0, err
	}
	if err = validateSystemSettings(doc); err != nil {
		return systemSettingsDoc{}, 0, err
	}
	// Existing stores may still contain the former UTC default.
	doc.Timezone = "Asia/Shanghai"
	return doc, version, nil
}

// patchSettings persists a validated document with optimistic concurrency.
func (s *server) patchSettings(c *gin.Context) {
	var req struct {
		ExpectedVersion      *int    `json:"expectedVersion"`
		Timezone             *string `json:"timezone"`
		HistoryRetentionDays *int    `json:"historyRetentionDays"`
		// IoTDB carries a connection change; password is a pointer so omitting it
		// keeps the stored secret while an empty value is rejected.
		IOTDB *struct {
			Host     string  `json:"host"`
			Port     int     `json:"port"`
			Username string  `json:"username"`
			Password *string `json:"password"`
		} `json:"iotdb"`
		ImportLimits *struct {
			MaxArchiveMB int `json:"maxArchiveMB"`
			MaxJSONMB    int `json:"maxJsonMB"`
			MaxEntries   int `json:"maxEntries"`
		} `json:"importLimits"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 4096)
	if err := c.ShouldBindJSON(&req); err != nil {
		fail(c, 400, "VALIDATION_ERROR", "请求体无效")
		return
	}
	// expectedVersion is unconditional: every patch must state the version it
	// was composed against, including the very first write (version 0). A blind
	// patch could silently undo a concurrent change made by another
	// administrator, so its absence is a validation error rather than an
	// implicit "whatever is current".
	if req.ExpectedVersion == nil {
		failFields(c, 400, "VALIDATION_ERROR", "修改设置需要 expectedVersion", [2]string{"expectedVersion", "required"})
		return
	}
	if req.Timezone == nil && req.HistoryRetentionDays == nil && req.IOTDB == nil && req.ImportLimits == nil {
		fail(c, 400, "VALIDATION_ERROR", "没有需要修改的字段")
		return
	}
	ctx := c.Request.Context()
	current, version, err := loadSystemSettings(ctx, s.db)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "读取设置失败")
		return
	}
	if version != *req.ExpectedVersion {
		fail(c, 409, "CONFLICT", "设置已被修改，请重新读取")
		return
	}
	var hotStore *historian.IoTDB
	defer func() {
		if hotStore != nil {
			hotStore.Close()
		}
	}()
	next := current
	if req.Timezone != nil {
		if strings.TrimSpace(*req.Timezone) != "Asia/Shanghai" {
			fail(c, 400, "VALIDATION_ERROR", "系统固定使用北京时间")
			return
		}
	}
	if req.HistoryRetentionDays != nil {
		next.HistoryRetentionDays = *req.HistoryRetentionDays
	}
	if req.IOTDB != nil {
		v := req.IOTDB
		// Empty host and username clears the persisted connection; the running
		// store keeps working until the next restart either way.
		if v.Host == "" && v.Username == "" && v.Password == nil {
			next.IoTDB = nil
			next.IoTDBPasswordCiphertext = ""
		} else {
			settings := iotdbSettings{Host: strings.TrimSpace(v.Host), Port: v.Port, Username: strings.TrimSpace(v.Username)}
			if err := validateIoTDBSettings(settings); err != nil {
				fail(c, 400, "VALIDATION_ERROR", err.Error())
				return
			}
			if v.Password != nil {
				if len(*v.Password) < 1 || len(*v.Password) > 1024 {
					fail(c, 400, "VALIDATION_ERROR", "IoTDB 密码必须为 1 至 1024 字节")
					return
				}
				sealed, err := sealIoTDBPassword(*v.Password)
				if err != nil {
					fail(c, 503, "KEY_UNAVAILABLE", err.Error())
					return
				}
				next.IoTDBPasswordCiphertext = sealed
			} else if next.IoTDBPasswordCiphertext == "" {
				fail(c, 400, "VALIDATION_ERROR", "首次保存 IoTDB 连接需要密码")
				return
			}
			next.IoTDB = &settings
			if s.history != nil {
				plain := ""
				if v.Password != nil {
					plain = *v.Password
				} else {
					plain, err = openIoTDBPassword(next.IoTDBPasswordCiphertext)
					if err != nil {
						fail(c, 503, "KEY_UNAVAILABLE", err.Error())
						return
					}
				}
				store, buildErr := historian.NewIoTDB(historian.Config{Host: settings.Host, Port: strconv.Itoa(settings.Port), Username: settings.Username, Password: plain, PoolSize: 4, TimeoutMS: 5000})
				if buildErr != nil {
					fail(c, 503, "HISTORIAN_UNAVAILABLE", "IoTDB 连接配置无法应用，设置未保存")
					return
				}
				hotStore = store
			}
		}
	}
	if req.ImportLimits != nil {
		v := importLimits{MaxArchiveMB: req.ImportLimits.MaxArchiveMB, MaxJSONMB: req.ImportLimits.MaxJSONMB, MaxEntries: req.ImportLimits.MaxEntries}
		if err := validateImportLimits(v); err != nil {
			fail(c, 400, "VALIDATION_ERROR", err.Error())
			return
		}
		next.ImportLimits = &v
	}
	if err = validateSystemSettings(next); err != nil {
		fail(c, 400, "VALIDATION_ERROR", err.Error())
		return
	}
	encoded, err := json.Marshal(next)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存设置失败")
		return
	}
	if version == 0 {
		// A concurrent first write can win the insert between the version read
		// and this statement; that is a version conflict, not a server error.
		if _, err = s.db.ExecContext(ctx, `INSERT INTO settings(key,value_json,version,updated_ms) VALUES(?,?,1,?)`, settingsKey, string(encoded), now()); err != nil {
			fail(c, 409, "CONFLICT", "设置已被修改，请重新读取")
			return
		}
		applyImportLimits(next.ImportLimits)
		if hotStore != nil && s.history != nil {
			if swapErr := s.history.swapStore(ctx, hotStore); swapErr != nil {
				fail(c, 503, "HISTORIAN_UNAVAILABLE", "历史库切换未完成，仍使用原历史库；新配置将在重启后尝试生效")
				return
			}
			hotStore = nil
		}
		ok(c, gin.H{"settings": settingsResponse(next), "version": 1})
		return
	}
	res, err := s.db.ExecContext(ctx, `UPDATE settings SET value_json=?,version=version+1,updated_ms=? WHERE key=? AND version=?`, string(encoded), now(), settingsKey, *req.ExpectedVersion)
	if err != nil {
		fail(c, 500, "INTERNAL_ERROR", "保存设置失败")
		return
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		fail(c, 409, "CONFLICT", "设置已被修改，请重新读取")
		return
	}
	applyImportLimits(next.ImportLimits)
	if hotStore != nil && s.history != nil {
		if swapErr := s.history.swapStore(ctx, hotStore); swapErr != nil {
			fail(c, 503, "HISTORIAN_UNAVAILABLE", "历史库切换未完成，仍使用原历史库；新配置将在重启后尝试生效")
			return
		}
		hotStore = nil
	}
	ok(c, gin.H{"settings": settingsResponse(next), "version": *req.ExpectedVersion + 1})
}

// testDependency probes a configured backend without exposing its address or
// error text. Used by the settings page before an operator relies on it.
func (s *server) testDependency(c *gin.Context) {
	var req struct {
		Kind string `json:"kind"`
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, 1024)
	if err := c.ShouldBindJSON(&req); err != nil || req.Kind != "iotdb" {
		fail(c, 400, "VALIDATION_ERROR", "仅支持测试 iotdb")
		return
	}
	if s.history == nil || s.history.activeStore() == nil {
		fail(c, 503, "HISTORIAN_UNAVAILABLE", "历史库未配置")
		return
	}
	select {
	case healthProbeSlot <- struct{}{}:
		defer func() { <-healthProbeSlot }()
		probe, cancel := context.WithTimeout(c.Request.Context(), 3*time.Second)
		defer cancel()
		if err := s.history.activeStore().Health(probe); err != nil {
			ok(c, gin.H{"kind": "iotdb", "status": "unavailable"})
			return
		}
		ok(c, gin.H{"kind": "iotdb", "status": "available"})
	default:
		fail(c, 429, "RATE_LIMITED", "已有依赖检查正在进行")
	}
}
