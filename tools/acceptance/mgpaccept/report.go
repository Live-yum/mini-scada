package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// writeRecordFiles 输出单个环境记录：<label>.json 与 <label>.md。
func writeRecordFiles(outDir string, record *Record) (string, string, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", err
	}
	stem := sanitizeLabel(record.Label)
	jsonPath := filepath.Join(outDir, stem+".json")
	mdPath := filepath.Join(outDir, stem+".md")
	if err := writeJSONFile(jsonPath, record); err != nil {
		return "", "", err
	}
	var builder strings.Builder
	renderRecordMarkdown(&builder, record, "#")
	if err := os.WriteFile(mdPath, []byte(builder.String()), 0o644); err != nil {
		return "", "", err
	}
	return jsonPath, mdPath, nil
}

// writeCombinedFiles 输出两套环境的汇总记录（artifacts/mgp-accept-YYYYMMDD.{json,md}）。
func writeCombinedFiles(outDir, name string, records []Record) (string, string, error) {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return "", "", err
	}
	combined := Combined{
		SchemaVersion: 1,
		Tool:          toolName,
		GeneratedAt:   nowRFC3339(),
		Status:        "passed",
		Environments:  records,
	}
	for _, record := range records {
		if record.Status != "passed" {
			combined.Status = "failed"
		}
		if combined.Commit == "" {
			combined.Commit = record.Commit
		}
	}
	jsonPath := filepath.Join(outDir, name+".json")
	mdPath := filepath.Join(outDir, name+".md")
	if err := writeJSONFile(jsonPath, combined); err != nil {
		return "", "", err
	}
	var builder strings.Builder
	renderCombinedMarkdown(&builder, combined)
	if err := os.WriteFile(mdPath, []byte(builder.String()), 0o644); err != nil {
		return "", "", err
	}
	return jsonPath, mdPath, nil
}

func writeJSONFile(path string, value any) error {
	var builder strings.Builder
	encoder := json.NewEncoder(&builder)
	encoder.SetEscapeHTML(false)
	encoder.SetIndent("", " ")
	if err := encoder.Encode(value); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(builder.String()), 0o644)
}

func loadRecords(paths []string) ([]Record, error) {
	records := make([]Record, 0, len(paths))
	for _, path := range paths {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, fmt.Errorf("读取记录 %s: %w", path, err)
		}
		var record Record
		if err := json.Unmarshal(data, &record); err != nil {
			return nil, fmt.Errorf("解析记录 %s: %w", path, err)
		}
		records = append(records, record)
	}
	return records, nil
}

func sanitizeLabel(label string) string {
	label = strings.ToLower(strings.TrimSpace(label))
	var builder strings.Builder
	for _, r := range label {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '-' {
			builder.WriteRune(r)
			continue
		}
		builder.WriteRune('-')
	}
	out := strings.Trim(builder.String(), "-")
	if out == "" {
		out = "run"
	}
	return out
}

func mark(passed bool) string {
	if passed {
		return "通过"
	}
	return "失败"
}

func statusText(status int) string {
	if status == 0 {
		return "-"
	}
	return fmt.Sprintf("%d", status)
}

func msText(ms int64) string {
	if ms == 0 {
		return "-"
	}
	return fmt.Sprintf("%dms", ms)
}

func emptyDash(value string) string {
	if strings.TrimSpace(value) == "" {
		return "-"
	}
	return value
}

// compactJSON 把缩进 JSON 压成单行，避免破坏 Markdown 表格。
func compactJSON(raw []byte) string {
	var buffer bytes.Buffer
	if err := json.Compact(&buffer, raw); err != nil {
		return oneLine(string(raw))
	}
	return buffer.String()
}

// oneLine 把多行错误/说明压成一行，避免破坏 Markdown 表格。
func oneLine(value string) string {
	value = strings.ReplaceAll(value, "\r", " ")
	value = strings.ReplaceAll(value, "\n", " ")
	return strings.TrimSpace(value)
}
