package transport

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"runtime"
	"strings"

	"github.com/gin-gonic/gin"
)

// This file owns the public failure classification. It is deliberately free of
// domain imports: each domain package injects its own known business errors as
// predicates through FailureRules, so the transport boundary never depends on
// scada/importer/... and the wire contract stays in one place.
//
// The invariant enforced here is that raw SQL/driver/storage text never reaches
// a 4xx response. Only two families of 4xx messages exist:
//   - fixed messages (not found, too large, malformed body, known driver
//     constraint failures), and
//   - business messages injected/created by the domain layer (Chinese or English
//     operator guidance such as "expectedVersion 必填"), which are safe by
//     contract because the domain deliberately wrote them for the operator.
//
// Anything that looks like storage text, and any recognizable Go runtime or
// programming error (a bug, not an input problem), is collapsed to an opaque
// 500 with the fixed internal message. Unrecognized non-storage text keeps the
// legacy business-validation channel (400 with the domain message): the
// classifier cannot prove it is a bug, and changing that channel would rewrite
// the operator-facing 4xx contract of every domain handler at once.

const (
	internalFailureMessage     = "服务内部错误"
	notFoundMessage            = "资源不存在"
	bodyTooLargeMessage        = "请求体过大"
	malformedBodyMessage       = "请求体为空或不是有效的 JSON"
	constraintConflictMessage  = "资源冲突：名称、标识或引用已被占用"
	inputConstraintMessage     = "字段校验失败"
	publishWarningsMessage     = "发布存在警告，需要显式确认"
	validationFailureCode      = "VALIDATION_ERROR"
	internalFailureCode        = "INTERNAL_ERROR"
	conflictFailureCode        = "CONFLICT"
	notFoundFailureCode        = "NOT_FOUND"
	payloadTooLargeFailureCode = "PAYLOAD_TOO_LARGE"
	publishWarningsFailureCode = "PUBLISH_WARNINGS"
)

// Failure is one classified service error as rendered on the wire. Status and
// Code are stable machine fields; Message is the only human text exposed.
type Failure struct {
	Status  int
	Code    string
	Message string
}

// FailureRules injects the domain predicates the transport package cannot know.
// A nil predicate never matches. Conflict messages keep their business text;
// publish warnings render a fixed message.
type FailureRules struct {
	// Conflict reports a known domain conflict (version/name/reference/...).
	Conflict func(error) bool
	// PublishWarnings reports the explicit publish-warning confirmation error.
	PublishWarnings func(error) bool
}

// Classify maps an error onto the fixed public contract. The order is part of
// the contract: injected business predicates first, then typed transport/storage
// sentinels, then known driver constraint codes, then opaque storage failures,
// and finally non-storage business validation messages.
func (r FailureRules) Classify(err error) Failure {
	switch {
	case err == nil:
		return Failure{http.StatusInternalServerError, internalFailureCode, internalFailureMessage}
	case r.Conflict != nil && r.Conflict(err):
		// Known domain conflicts keep their operator-facing business message.
		return Failure{http.StatusConflict, conflictFailureCode, err.Error()}
	case r.PublishWarnings != nil && r.PublishWarnings(err):
		return Failure{http.StatusConflict, publishWarningsFailureCode, publishWarningsMessage}
	case errors.Is(err, sql.ErrNoRows):
		return Failure{http.StatusNotFound, notFoundFailureCode, notFoundMessage}
	case isBodyTooLarge(err):
		return Failure{http.StatusRequestEntityTooLarge, payloadTooLargeFailureCode, bodyTooLargeMessage}
	case isMalformedRequestBody(err):
		return Failure{http.StatusBadRequest, validationFailureCode, malformedBodyMessage}
	case isKnownConstraintConflict(err):
		// Known constraint conflicts (UNIQUE/PRIMARY KEY/FOREIGN KEY) are stable
		// business conflicts, but only the driver code decides; never the text.
		return Failure{http.StatusConflict, conflictFailureCode, constraintConflictMessage}
	case isKnownInputConstraint(err):
		return Failure{http.StatusBadRequest, validationFailureCode, inputConstraintMessage}
	case isInternalStorageError(err):
		return Failure{http.StatusInternalServerError, internalFailureCode, internalFailureMessage}
	}
	// No storage type and no SQL/driver marker: this is a domain validation
	// message (the operator must act on it) or an unknown programming error.
	if looksLikeStorageText(err) {
		return Failure{http.StatusInternalServerError, internalFailureCode, internalFailureMessage}
	}
	if isProgrammingError(err) {
		// A recognizable Go runtime/programming error is a bug, not something the
		// operator can fix by changing the request: collapse it to the same opaque
		// 500 as storage failures and never echo the original text.
		return Failure{http.StatusInternalServerError, internalFailureCode, internalFailureMessage}
	}
	return Failure{http.StatusBadRequest, validationFailureCode, err.Error()}
}

// Write renders the failure envelope and keeps the historical requestId field.
// It does not abort the handler chain; callers return immediately afterwards.
func (f Failure) Write(c *gin.Context) {
	c.JSON(f.Status, gin.H{
		"error":     gin.H{"code": f.Code, "message": f.Message, "details": []any{}},
		"requestId": requestID(c),
	})
}

// isMalformedRequestBody covers body-less requests (io.EOF) and JSON decoding
// failures, which previously surfaced as a bare "EOF" or decoder text.
func isMalformedRequestBody(err error) bool {
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return true
	}
	var syntax *json.SyntaxError
	var typeErr *json.UnmarshalTypeError
	return errors.As(err, &syntax) || errors.As(err, &typeErr)
}

func isBodyTooLarge(err error) bool {
	var tooLarge *http.MaxBytesError
	return errors.As(err, &tooLarge)
}

// driverCode returns the database driver code when the error chain exposes one.
func driverCode(err error) (int, bool) {
	var coded interface{ Code() int }
	if !errors.As(err, &coded) {
		return 0, false
	}
	return coded.Code(), true
}

// isKnownConstraintConflict recognizes business-visible uniqueness/reference
// conflicts (duplicate name or slug, a row that is still referenced). Only the
// SQLite driver codes are trusted here: matching text such as "primary key" or
// "unique constraint failed" would misclassify a business message that merely
// mentions those words.
func isKnownConstraintConflict(err error) bool {
	code, ok := driverCode(err)
	if !ok {
		return false
	}
	switch code {
	case 2067, 1555, 787: // SQLITE_CONSTRAINT_UNIQUE/PRIMARYKEY/FOREIGNKEY
		return true
	}
	return false
}

// isKnownInputConstraint recognizes NOT NULL/CHECK constraint failures, which
// are invalid field values rather than storage faults. Driver code only, for
// the same reason as isKnownConstraintConflict.
func isKnownInputConstraint(err error) bool {
	code, ok := driverCode(err)
	if !ok {
		return false
	}
	switch code {
	case 1299, 275: // SQLITE_CONSTRAINT_NOTNULL/CHECK
		return true
	}
	return false
}

// isInternalStorageError recognizes database, driver and filesystem failures by
// type: a driver code, a closed/cancelled transaction, a context verdict or a
// filesystem PathError. Any driver code not explicitly mapped above is an
// internal failure, never a business conflict.
func isInternalStorageError(err error) bool {
	if _, ok := driverCode(err); ok {
		return true
	}
	if errors.Is(err, sql.ErrConnDone) || errors.Is(err, sql.ErrTxDone) || errors.Is(err, driver.ErrBadConn) ||
		errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var pathErr *fs.PathError
	return errors.As(err, &pathErr)
}

// storageTextMarkers are stable SQL/driver fragments used only as a fallback for
// errors that database/sql or a driver wrapped without an inspectable type.
// Full phrases are required so ordinary business text (for example a message
// that mentions a "primary key" or a protocol named "mysql") is not swallowed.
var storageTextMarkers = []string{
	"sql:", "sqlite", "sql logic error", "sql statement",
	"constraint failed", "constraint violation",
	"unique constraint failed", "foreign key constraint failed",
	"not null constraint failed", "check constraint failed",
	"no such table", "no such column", "no such function", "no such module",
	"database is closed", "database is locked", "database table is locked",
	"database disk image is malformed", "database or disk is full",
	"readonly database", "read-only database", "unable to open database",
	"disk i/o error", "out of memory",
	"syntax error", `near "`, "malformed database schema",
	"transaction has already been committed or rolled back",
}

func looksLikeStorageText(err error) bool {
	message := strings.ToLower(err.Error())
	for _, marker := range storageTextMarkers {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}

// programmingTextMarkers are conservative, unambiguous Go runtime/technical
// fragments. They are matched only as a fallback for programming errors that
// lost their runtime.Error type (for example after formatting the panic value
// into a new error). Ordinary business text never contains these phrases, so the
// existing operator-facing 400 channel is untouched.
var programmingTextMarkers = []string{
	"runtime error:",
	"nil pointer dereference",
	"invalid memory address",
	"index out of range",
	"slice bounds out of range",
	"integer divide by zero",
	"concurrent map read",
	"concurrent map write",
	"interface conversion: interface {}",
	"unexpected programming error",
	"unexpected internal error",
}

// isProgrammingError reports whether err is a recognizable programming failure:
// a Go runtime panic value (runtime.Error, possibly wrapped) or one of the
// stable technical markers above. It is deliberately narrow: unrecognized text
// is not assumed to be a bug, because the legacy classifier treats non-storage
// text as domain business validation. A recognized programming error is always
// rendered as the fixed opaque 500, never with its original text.
func isProgrammingError(err error) bool {
	if err == nil {
		return false
	}
	var runtimeErr runtime.Error
	if errors.As(err, &runtimeErr) {
		return true
	}
	message := strings.ToLower(err.Error())
	for _, marker := range programmingTextMarkers {
		if strings.Contains(message, marker) {
			return true
		}
	}
	return false
}
