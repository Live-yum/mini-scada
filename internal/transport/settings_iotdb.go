package transport

import (
	"context"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"strconv"
	"strings"

	"github.com/gin-gonic/gin"
	"mini-scada/internal/secret"
)

const iotdbSettingsContext = "settings:iotdb:password"

// iotdbSettings is the persisted IoTDB address without the secret.
type iotdbSettings struct {
	Host     string `json:"host"`
	Port     int    `json:"port"`
	Username string `json:"username"`
}

func validIoTDBValue(value string, max int) bool {
	return len(value) > 0 && len(value) <= max && !strings.ContainsAny(value, "\x00\r\n\t ")
}

func validateIoTDBSettings(v iotdbSettings) error {
	if !validIoTDBValue(v.Host, 255) || strings.ContainsAny(v.Host, "/;") {
		return errors.New("IoTDB 主机无效")
	}
	if v.Port < 1 || v.Port > 65535 {
		return errors.New("IoTDB 端口无效")
	}
	if !validIoTDBValue(v.Username, 128) {
		return errors.New("IoTDB 用户名无效")
	}
	return nil
}

// settingsResponse filters the sealed password before anything leaves the server.
func settingsResponse(doc systemSettingsDoc) gin.H {
	out := gin.H{"timezone": doc.Timezone, "historyRetentionDays": doc.HistoryRetentionDays}
	if doc.IoTDB != nil {
		out["iotdb"] = gin.H{"host": doc.IoTDB.Host, "port": doc.IoTDB.Port, "username": doc.IoTDB.Username, "hasPassword": doc.IoTDBPasswordCiphertext != ""}
	}
	if doc.ImportLimits != nil {
		out["importLimits"] = importLimitsResponse(doc.ImportLimits)
	}
	return out
}

// openIoTDBPassword decrypts a stored sealed password for a runtime store swap.
func openIoTDBPassword(ciphertext string) (string, error) {
	if ciphertext == "" {
		return "", errors.New("IoTDB 密码未保存")
	}
	box, err := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
	if err != nil {
		return "", errors.New("主密钥未配置或无效，无法读取已保存的 IoTDB 密码")
	}
	raw, err := base64.StdEncoding.DecodeString(ciphertext)
	if err != nil {
		return "", errors.New("已保存的 IoTDB 密码格式无效")
	}
	plain, err := box.Open(iotdbSettingsContext, raw)
	if err != nil {
		return "", errors.New("已保存的 IoTDB 密码无法解密")
	}
	return string(plain), nil
}

func sealIoTDBPassword(password string) (string, error) {
	box, err := secret.FromBase64(os.Getenv("MINISCADA_MASTER_KEY"))
	if err != nil {
		return "", errors.New("主密钥未配置或无效，无法保存 IoTDB 密码")
	}
	sealed, err := box.Seal(iotdbSettingsContext, []byte(password))
	if err != nil {
		return "", errors.New("IoTDB 密码加密失败")
	}
	return base64.StdEncoding.EncodeToString(sealed), nil
}

// resolveIoTDBConfig prefers the persisted configuration over environment
// variables so a saved change takes effect on the next restart, and fails closed
// when the stored secret cannot be decrypted.
func resolveIoTDBConfig(ctx context.Context, db *sql.DB) (host, port, user, pass string, ok bool, err error) {
	doc, _, err := loadSystemSettings(ctx, db)
	if err != nil {
		return "", "", "", "", false, err
	}
	if doc.IoTDB == nil {
		return "", "", "", "", false, nil
	}
	if doc.IoTDBPasswordCiphertext == "" {
		return "", "", "", "", false, errors.New("已保存的 IoTDB 配置缺少密码")
	}
	plain, err := openIoTDBPassword(doc.IoTDBPasswordCiphertext)
	if err != nil {
		return "", "", "", "", false, err
	}
	return doc.IoTDB.Host, strconv.Itoa(doc.IoTDB.Port), doc.IoTDB.Username, plain, true, nil
}
