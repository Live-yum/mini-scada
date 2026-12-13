package transport

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"mini-scada/internal/audit"
	"mini-scada/internal/templates"

	"github.com/gin-gonic/gin"
)

const componentTemplateAuditID = "componentTemplateAuditID"

func (s *server) registerComponentTemplates(a *gin.RouterGroup) {
	a.GET("/component-templates", s.listComponentTemplates)
	a.POST("/component-templates", s.createComponentTemplate)
	a.GET("/component-templates/:id", s.getComponentTemplate)
	a.PUT("/component-templates/:id/archived", s.archiveComponentTemplate)
}
func componentTemplateError(c *gin.Context, err error) {
	switch {
	case errors.Is(err, templates.ErrInput):
		fail(c, 400, "VALIDATION_ERROR", "模板只支持无动态绑定的矩形、椭圆、文本和折线；请检查数量、样式和尺寸")
	case errors.Is(err, sql.ErrNoRows):
		fail(c, 404, "NOT_FOUND", "组件模板不存在")
	case errors.Is(err, templates.ErrConflict):
		fail(c, 409, "CONFLICT", "模板版本已变化，请刷新后重试")
	case errors.Is(err, templates.ErrCapacity):
		fail(c, 409, "CONFLICT", "组件模板库已达到 500 条上限（含归档）")
	default:
		fail(c, 500, "INTERNAL_ERROR", "组件模板操作失败")
	}
}
func templateJSON(c *gin.Context, limit int64, value any) bool {
	r := json.NewDecoder(http.MaxBytesReader(c.Writer, c.Request.Body, limit))
	r.DisallowUnknownFields()
	return r.Decode(value) == nil && r.Decode(new(json.RawMessage)) == io.EOF
}
func (s *server) createComponentTemplate(c *gin.Context) {
	var input struct {
		Name     string          `json:"name"`
		Document json.RawMessage `json:"document"`
	}
	if !templateJSON(c, templates.MaxDocumentBytes+4096, &input) {
		componentTemplateError(c, templates.ErrInput)
		return
	}
	item, err := (templates.Store{DB: s.db}).Create(c.Request.Context(), input.Name, input.Document)
	if err != nil {
		componentTemplateError(c, err)
		return
	}
	c.Set(componentTemplateAuditID, item.ID)
	c.Header("Cache-Control", "private, no-store")
	ok(c, item)
}
func (s *server) getComponentTemplate(c *gin.Context) {
	id := audit.SafeID(c.Param("id"))
	item, err := (templates.Store{DB: s.db}).Get(c.Request.Context(), id)
	if err != nil {
		componentTemplateError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, item)
}
func (s *server) listComponentTemplates(c *gin.Context) {
	if len(c.Request.URL.RawQuery) > 512 {
		componentTemplateError(c, templates.ErrInput)
		return
	}
	q, err := url.ParseQuery(c.Request.URL.RawQuery)
	valid := err == nil
	for key, values := range q {
		valid = valid && (key == "afterId" || key == "limit" || key == "archived") && len(values) == 1 && values[0] != ""
	}
	archived := q.Get("archived")
	valid = valid && (archived == "" || archived == "true" || archived == "false")
	limit := 30
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		valid = valid && err == nil && strconv.Itoa(n) == raw && n >= 1 && n <= 100
		limit = n
	}
	if !valid {
		componentTemplateError(c, templates.ErrInput)
		return
	}
	page, err := (templates.Store{DB: s.db}).List(c.Request.Context(), archived == "true", q.Get("afterId"), limit)
	if err != nil {
		componentTemplateError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, page)
}
func (s *server) archiveComponentTemplate(c *gin.Context) {
	id := audit.SafeID(c.Param("id"))
	var input struct {
		Archived        *bool  `json:"archived"`
		ExpectedVersion string `json:"expectedVersion"`
	}
	if id == "" || !templateJSON(c, 1024, &input) || input.Archived == nil {
		componentTemplateError(c, templates.ErrInput)
		return
	}
	version, valid := alarmSequence(input.ExpectedVersion)
	if !valid || version == 0 {
		componentTemplateError(c, templates.ErrInput)
		return
	}
	item, err := (templates.Store{DB: s.db}).SetArchived(c.Request.Context(), id, version, *input.Archived)
	if err != nil {
		componentTemplateError(c, err)
		return
	}
	c.Header("Cache-Control", "private, no-store")
	ok(c, item)
}
