// Package generator — движок генерации тестовых данных.
package generator

import (
	"encoding/hex"
	"fmt"
	"math/rand"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
)

// placeholderRe ищет плейсхолдеры вида $(NAME) или $(NAME:args).
var placeholderRe = regexp.MustCompile(`\$\(([^)]+)\)`)

// Resolve заменяет все плейсхолдеры $(…) в шаблоне template.
// seq — порядковый номер строки в рамках блока (для $(seq)).
func Resolve(template string, seq int64) string {
	return placeholderRe.ReplaceAllStringFunc(template, func(match string) string {
		inner := match[2 : len(match)-1] // убираем $( и )
		return resolveExpr(inner, seq)
	})
}

// ResolveTime разбирает плейсхолдер localTime и возвращает time.Time.
// Поддерживает: $(CURRENT_TIMESTAMP), $(CURRENT_TIMESTAMP-1DAY), $(CURRENT_TIMESTAMP-2H), $(CURRENT_TIMESTAMP-30M).
func ResolveTime(template string) time.Time {
	m := placeholderRe.FindStringSubmatch(template)
	if m == nil {
		// Попытка распарсить как литеральную строку
		for _, layout := range []string{
			"2006-01-02 15:04:05.000000000",
			"2006-01-02 15:04:05.000000",
			"2006-01-02 15:04:05",
			time.RFC3339Nano,
		} {
			if t, err := time.Parse(layout, strings.TrimSpace(template)); err == nil {
				return t
			}
		}
		return time.Now()
	}
	return resolveTimestampExpr(m[1])
}

// resolveExpr разбирает одно выражение внутри $(...).
func resolveExpr(expr string, seq int64) string {
	switch {
	case strings.HasPrefix(expr, "CURRENT_TIMESTAMP"):
		return resolveTimestampExpr(expr).Format("2006-01-02 15:04:05.000000000")

	case expr == "uuid":
		return uuid.New().String()

	case expr == "seq":
		return strconv.FormatInt(seq, 10)

	case expr == "random_ip":
		return fmt.Sprintf("%d.%d.%d.%d",
			rand.Intn(254)+1, rand.Intn(256), rand.Intn(256), rand.Intn(254)+1)

	case strings.HasPrefix(expr, "one_of:"):
		choices := strings.Split(expr[7:], ",")
		if len(choices) == 0 {
			return ""
		}
		return choices[rand.Intn(len(choices))]

	case strings.HasPrefix(expr, "num:"):
		return resolveNum(expr[4:])

	case strings.HasPrefix(expr, "random_text_"):
		return resolveRandomText(expr[12:])

	case strings.HasPrefix(expr, "random_hex_"):
		n, err := strconv.Atoi(expr[11:])
		if err != nil || n <= 0 {
			n = 16
		}
		return randomHex(n)

	case strings.HasPrefix(expr, "random_word_"):
		n, err := strconv.Atoi(expr[12:])
		if err != nil || n <= 0 {
			n = 3
		}
		return randomWords(n)

	default:
		// Неизвестный плейсхолдер — возвращаем как есть
		return "$(" + expr + ")"
	}
}

// resolveTimestampExpr разбирает CURRENT_TIMESTAMP[±OFFSET] и возвращает time.Time.
func resolveTimestampExpr(expr string) time.Time {
	t := time.Now()
	rest := expr[len("CURRENT_TIMESTAMP"):]
	if rest == "" {
		return t
	}
	if !strings.HasPrefix(rest, "-") {
		return t
	}
	rest = rest[1:] // убираем "-"
	switch {
	case strings.HasSuffix(rest, "DAY"):
		n, _ := strconv.Atoi(rest[:len(rest)-3])
		return t.Add(-time.Duration(n) * 24 * time.Hour)
	case strings.HasSuffix(rest, "H"):
		n, _ := strconv.Atoi(rest[:len(rest)-1])
		return t.Add(-time.Duration(n) * time.Hour)
	case strings.HasSuffix(rest, "M"):
		n, _ := strconv.Atoi(rest[:len(rest)-1])
		return t.Add(-time.Duration(n) * time.Minute)
	}
	return t
}

// resolveNum разбирает "MINtoMAX" и возвращает случайное целое в диапазоне [MIN, MAX].
func resolveNum(s string) string {
	parts := strings.SplitN(s, "to", 2)
	if len(parts) != 2 {
		return "0"
	}
	min, errMin := strconv.Atoi(parts[0])
	max, errMax := strconv.Atoi(parts[1])
	if errMin != nil || errMax != nil || max < min {
		return "0"
	}
	if max == min {
		return strconv.Itoa(min)
	}
	return strconv.Itoa(min + rand.Intn(max-min+1))
}

// resolveRandomText разбирает суффикс после "random_text_": либо "N", либо "SUBSTR_N".
func resolveRandomText(rest string) string {
	// Пробуем как чистое число
	if n, err := strconv.Atoi(rest); err == nil && n > 0 {
		return randomString(n)
	}
	// Иначе: последний сегмент — число, остальное — подстрока
	idx := strings.LastIndex(rest, "_")
	if idx >= 0 {
		nStr := rest[idx+1:]
		substr := rest[:idx]
		if n, err := strconv.Atoi(nStr); err == nil && n > 0 {
			return randomStringWithSubstr(substr, n)
		}
	}
	return randomString(20)
}

// ---- вспомогательные функции генерации ----

const letterBytes = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"

func randomString(n int) string {
	if n <= 0 {
		return ""
	}
	b := make([]byte, n)
	for i := range b {
		b[i] = letterBytes[rand.Intn(len(letterBytes))]
	}
	return string(b)
}

func randomStringWithSubstr(substr string, n int) string {
	slen := len(substr)
	if slen >= n {
		return substr[:n]
	}
	pos := rand.Intn(n - slen + 1)
	return randomString(pos) + substr + randomString(n-pos-slen)
}

func randomHex(n int) string {
	if n <= 0 {
		return ""
	}
	byteLen := (n + 1) / 2
	b := make([]byte, byteLen)
	for i := range b {
		b[i] = byte(rand.Intn(256))
	}
	return hex.EncodeToString(b)[:n]
}

var wordList = []string{
	"alpha", "bravo", "charlie", "delta", "echo", "foxtrot", "golf", "hotel",
	"india", "juliet", "kilo", "lima", "mike", "november", "oscar", "papa",
	"quebec", "romeo", "sierra", "tango", "uniform", "victor", "whiskey",
	"xray", "yankee", "zulu", "error", "info", "warn", "debug", "trace",
	"request", "response", "service", "handler", "gateway", "client", "server",
	"timeout", "retry", "failed", "success", "connect", "disconnect", "process",
}

func randomWords(n int) string {
	if n <= 0 {
		return ""
	}
	words := make([]string, n)
	for i := range words {
		words[i] = wordList[rand.Intn(len(wordList))]
	}
	return strings.Join(words, " ")
}
