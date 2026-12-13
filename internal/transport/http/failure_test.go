package transport

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"runtime"
	"strings"
	"testing"
)

var errTestConflict = errors.New("test conflict")

// codeError simulates a database driver error with a SQLite result code.
type codeError int

func (e codeError) Error() string { return fmt.Sprintf("driver failure %d", int(e)) }
func (e codeError) Code() int     { return int(e) }

// Non-storage domain validation messages stay actionable 400s: the operator
// must see the Chinese guidance, and only SQL/driver text is forbidden in 4xx.
func TestClassifyKeepsBusinessValidationMessages(t *testing.T) {
	rules := FailureRules{Conflict: func(err error) bool { return errors.Is(err, errTestConflict) }}
	for _, message := range []string{"expectedVersion 必填", "文件夹名称必须为 1 至 120 字节", "没有需要修改的字段"} {
		got := rules.Classify(errors.New(message))
		if got.Status != http.StatusBadRequest || got.Code != "VALIDATION_ERROR" || got.Message != message {
			t.Fatalf("%q classified as %+v", message, got)
		}
	}
}

// A business message that merely mentions "primary key" must not be mistaken
// for a driver constraint conflict: the constraint whitelist is code-only.
func TestClassifyPrimaryKeyBusinessMessageIsNotConflict(t *testing.T) {
	message := "业务校验：primary key 字段必须唯一"
	got := (FailureRules{}).Classify(errors.New(message))
	if got.Status == http.StatusConflict || got.Code == "CONFLICT" {
		t.Fatalf("business message misclassified as conflict: %+v", got)
	}
	if got.Message != message {
		t.Fatalf("business message lost: %+v", got)
	}
}

// Known driver constraints are classified by Code() only: uniqueness and
// reference conflicts are 409, invalid field values are 400, everything else is
// an opaque 500. No table/column/value text is ever exposed.
func TestClassifyDriverConstraintCodes(t *testing.T) {
	tests := []struct {
		code   int
		status int
		want   string
	}{
		{2067, http.StatusConflict, "CONFLICT"},
		{1555, http.StatusConflict, "CONFLICT"},
		{787, http.StatusConflict, "CONFLICT"},
		{1299, http.StatusBadRequest, "VALIDATION_ERROR"},
		{275, http.StatusBadRequest, "VALIDATION_ERROR"},
		{1, http.StatusInternalServerError, "INTERNAL_ERROR"},
		{9999, http.StatusInternalServerError, "INTERNAL_ERROR"},
	}
	for _, tc := range tests {
		got := (FailureRules{}).Classify(codeError(tc.code))
		if got.Status != tc.status || got.Code != tc.want {
			t.Fatalf("driver code %d classified as %+v", tc.code, got)
		}
		lower := strings.ToLower(got.Message)
		for _, leak := range []string{"driver failure", "constraint", "primary key", "foreign key"} {
			if strings.Contains(lower, leak) {
				t.Fatalf("driver code %d leaks %q: %q", tc.code, leak, got.Message)
			}
		}
	}
}

func TestClassifyTransportSentinels(t *testing.T) {
	tests := []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"no rows", sql.ErrNoRows, http.StatusNotFound, "NOT_FOUND"},
		{"body too large", &http.MaxBytesError{Limit: 8}, http.StatusRequestEntityTooLarge, "PAYLOAD_TOO_LARGE"},
		{"empty body", io.EOF, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"unexpected eof", io.ErrUnexpectedEOF, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"json syntax", &json.SyntaxError{Offset: 1}, http.StatusBadRequest, "VALIDATION_ERROR"},
		{"json type", &json.UnmarshalTypeError{Value: "number"}, http.StatusBadRequest, "VALIDATION_ERROR"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := (FailureRules{}).Classify(tc.err)
			if got.Status != tc.status || got.Code != tc.code {
				t.Fatalf("%v classified as %+v", tc.err, got)
			}
			if tc.status == http.StatusBadRequest && got.Message != "请求体为空或不是有效的 JSON" {
				t.Fatalf("%v message = %q", tc.err, got.Message)
			}
		})
	}
}

func TestClassifyInternalStorageByType(t *testing.T) {
	pathErr := &fs.PathError{Op: "open", Path: "/secret/path", Err: errors.New("denied")}
	for _, err := range []error{
		driver.ErrBadConn,
		sql.ErrConnDone,
		sql.ErrTxDone,
		context.Canceled,
		context.DeadlineExceeded,
		pathErr,
	} {
		got := (FailureRules{}).Classify(err)
		if got.Status != http.StatusInternalServerError || got.Code != "INTERNAL_ERROR" || got.Message != "服务内部错误" {
			t.Fatalf("%v classified as %+v", err, got)
		}
	}
}

// SQL/driver text that reaches the classifier without an inspectable type must
// never appear in a 4xx response, including wrapped and raw-text errors.
func TestClassifySQLTextNeverLeaksInto4xx(t *testing.T) {
	cases := []error{
		errors.New("SQL logic error: no such table: points"),
		errors.New("constraint failed: UNIQUE constraint failed: points.code"),
		errors.New("syntax error near SELECT"),
		errors.New("database is locked"),
		errors.New("database disk image is malformed"),
		errors.New("disk I/O error"),
		errors.New("sql: transaction has already been committed or rolled back"),
		errors.New("readonly database"),
		fmt.Errorf("load point: %w", errors.New("no such column: p.missing")),
	}
	for _, err := range cases {
		got := (FailureRules{}).Classify(err)
		if got.Status != http.StatusInternalServerError || got.Code != "INTERNAL_ERROR" || got.Message != "服务内部错误" {
			t.Fatalf("%v classified as %+v", err, got)
		}
	}
}

// The injected domain predicates are checked before any generic rule so known
// business conflicts keep their operator-facing text.
func TestFailureRulesInjectedPredicates(t *testing.T) {
	conflict := errors.New("画面仍被其他画面的跳转引用（3 处跳转）")
	publish := errors.New("publish requires warning confirmation")
	rules := FailureRules{
		Conflict:        func(err error) bool { return errors.Is(err, conflict) },
		PublishWarnings: func(err error) bool { return errors.Is(err, publish) },
	}
	if got := rules.Classify(conflict); got.Status != http.StatusConflict || got.Code != "CONFLICT" || got.Message != conflict.Error() {
		t.Fatalf("conflict = %+v", got)
	}
	if got := rules.Classify(fmt.Errorf("wrap: %w", publish)); got.Status != http.StatusConflict || got.Code != "PUBLISH_WARNINGS" || got.Message != "发布存在警告，需要显式确认" {
		t.Fatalf("publish warnings = %+v", got)
	}
	if got := (FailureRules{}).Classify(conflict); got.Status != http.StatusBadRequest {
		t.Fatalf("without predicate the error should fall through to business validation: %+v", got)
	}
	if got := rules.Classify(nil); got.Status != http.StatusInternalServerError {
		t.Fatalf("nil classified as %+v", got)
	}
}

func TestFailureWritesFixedEnvelope(t *testing.T) {
	ctx, recorder := newTestContext()
	Failure{Status: http.StatusNotFound, Code: "NOT_FOUND", Message: "资源不存在"}.Write(ctx)
	if recorder.Code != http.StatusNotFound {
		t.Fatalf("status = %d", recorder.Code)
	}
	want := "{\"error\":{\"code\":\"NOT_FOUND\",\"details\":[],\"message\":\"资源不存在\"},\"requestId\":\"req-123\"}"
	if got := recorder.Body.String(); got != want {
		t.Fatalf("body = %s, want %s", got, want)
	}
	if ctx.IsAborted() {
		t.Fatal("Write must not abort the handler chain; scada handlers return explicitly")
	}
}

// recoverRuntimeError turns a recovered panic into an error the same way a
// handler-level panic recovery does: a runtime.Error stays inspectable through
// errors.As, while any other panic value becomes an opaque wrapped error.
func recoverRuntimeError(fn func()) (err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			if runtimeErr, ok := recovered.(runtime.Error); ok {
				err = runtimeErr
				return
			}
			err = fmt.Errorf("panic: %v", recovered)
		}
	}()
	fn()
	return nil
}

// TestClassifyRuntimePanicIsOpaque500 covers R8: a Go runtime panic converted to
// an error is a programming bug, so it must become the fixed 500 INTERNAL_ERROR
// message instead of leaking its text through the business-validation 400 path.
func TestClassifyRuntimePanicIsOpaque500(t *testing.T) {
	runtimeErr := recoverRuntimeError(func() {
		var values []int
		_ = values[3] // index out of range panic
	})
	if runtimeErr == nil {
		t.Fatal("expected a recovered runtime error")
	}
	cases := map[string]error{
		"raw":     runtimeErr,
		"wrapped": fmt.Errorf("list points: %w", runtimeErr),
	}
	for name, err := range cases {
		t.Run(name, func(t *testing.T) {
			got := (FailureRules{}).Classify(err)
			if got.Status != http.StatusInternalServerError || got.Code != "INTERNAL_ERROR" || got.Message != "服务内部错误" {
				t.Fatalf("runtime error classified as %+v", got)
			}
			lower := strings.ToLower(got.Message)
			for _, leak := range []string{"index", "range", "panic", "runtime"} {
				if strings.Contains(lower, leak) {
					t.Fatalf("runtime error text leaked into the response: %q", got.Message)
				}
			}
		})
	}
}

// TestClassifyProgrammingErrorTextLosesText covers the formatted-panic fallback:
// runtime panic text that lost its runtime.Error type is still recognized by the
// conservative technical markers and collapsed to the same opaque 500.
func TestClassifyProgrammingErrorTextLosesText(t *testing.T) {
	for _, err := range []error{
		errors.New("unexpected programming error"),
		fmt.Errorf("store swap: %w", errors.New("unexpected programming error")),
		errors.New("runtime error: invalid memory address or nil pointer dereference"),
		errors.New("panic: runtime error: index out of range [3] with length 1"),
		errors.New("runtime error: integer divide by zero"),
		errors.New("fatal error: concurrent map read and map write"),
		errors.New("interface conversion: interface {} is nil, not string"),
	} {
		got := (FailureRules{}).Classify(err)
		if got.Status != http.StatusInternalServerError || got.Code != "INTERNAL_ERROR" || got.Message != "服务内部错误" {
			t.Fatalf("%v classified as %+v, want an opaque 500", err, got)
		}
		for _, leak := range []string{"unexpected", "runtime", "index", "divide", "concurrent", "interface conversion"} {
			if strings.Contains(strings.ToLower(got.Message), leak) {
				t.Fatalf("%v leaked %q into the response: %q", err, leak, got.Message)
			}
		}
	}
}

// TestClassifyStillKeepsDeliberateBusinessText pins the other side of the R8
// boundary: unrecognized non-storage text is not assumed to be a bug and keeps
// the legacy operator-facing 400 channel, in Chinese and English alike.
func TestClassifyStillKeepsDeliberateBusinessText(t *testing.T) {
	for _, message := range []string{
		"expectedVersion 必填",
		"invalid request",
		"parameters exceed limit",
		"asset unavailable",
	} {
		got := (FailureRules{}).Classify(errors.New(message))
		if got.Status != http.StatusBadRequest || got.Code != "VALIDATION_ERROR" || got.Message != message {
			t.Fatalf("business message %q classified as %+v", message, got)
		}
	}
}
