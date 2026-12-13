// Package lang resolves optional language resources without bundling project data.
package lang

import (
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// PlaceholderPattern matches a language resource placeholder like @144@.
var PlaceholderPattern = regexp.MustCompile(`@(\d+)@`)

// Resolve 对应 language.resolve_language：展开已知编号，返回替换后的
// 文字和仍未识别的编号（升序）。
func Resolve(text string) (string, []int, error) {
	return resolveLanguage(text)
}

var languageTables struct {
	once    sync.Once
	strings map[int]string
	err     error
}

// chineseStrings 对应 language.chinese_strings：加载可选语言表，值冲突的编号
// 视为歧义并丢弃。
func chineseStrings() (map[int]string, error) {
	languageTables.once.Do(func() {
		languageTables.strings, languageTables.err = loadLanguageTables()
	})
	return languageTables.strings, languageTables.err
}

func loadLanguageTables() (map[int]string, error) {
	result := map[int]string{}
	ambiguous := map[int]bool{}
	name := os.Getenv("MINISCADA_MGP_LANGUAGE_FILE")
	if name == "" {
		return result, nil
	}

	raw, err := os.ReadFile(name)
	if err != nil {
		return nil, err
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil {
		return nil, err
	}
	text := strings.ReplaceAll(string(decoded), "\r\n", "\n")
	text = strings.ReplaceAll(text, "\r", "\n")
	for _, line := range strings.Split(text, "\n") {
		key, value, found := strings.Cut(line, "=")
		if !found || !isDecimal(key) {
			continue
		}
		number, err := strconv.Atoi(key)
		if err != nil {
			continue
		}
		if existing, ok := result[number]; ok && existing != value {
			ambiguous[number] = true
		} else {
			result[number] = value
		}
	}
	for number := range ambiguous {
		delete(result, number)
	}
	return result, nil
}

func isDecimal(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

// resolveLanguage 对应 language.resolve_language：展开已知编号，返回替换后的
// 文字和仍未识别的编号（升序）。
func resolveLanguage(text string) (string, []int, error) {
	table, err := chineseStrings()
	if err != nil {
		return "", nil, err
	}
	missing := map[int]bool{}
	resolved := PlaceholderPattern.ReplaceAllStringFunc(text, func(match string) string {
		number, err := strconv.Atoi(match[1 : len(match)-1])
		if err != nil {
			return match
		}
		if value, ok := table[number]; ok {
			return value
		}
		missing[number] = true
		return match
	})
	numbers := make([]int, 0, len(missing))
	for number := range missing {
		numbers = append(numbers, number)
	}
	sort.Ints(numbers)
	return resolved, numbers, nil
}
