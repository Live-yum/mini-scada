package alarm

type Severity string

const (
	SeverityInfo     Severity = "info"
	SeverityWarning  Severity = "warning"
	SeverityCritical Severity = "critical"
)

// Normalized preserves the original API which did not accept a severity.
func (s Severity) Normalized() (Severity, bool) {
	if s == "" {
		s = SeverityWarning
	}
	return s, s == SeverityInfo || s == SeverityWarning || s == SeverityCritical
}
