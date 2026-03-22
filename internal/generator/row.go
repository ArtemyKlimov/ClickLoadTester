package generator

import (
	"fmt"
	"strconv"
	"time"

	"clickloadtester/internal/config"
)

// LogRow — структура строки таблицы logs_db.app_logs_v16.
// Теги ch:"..." соответствуют именам колонок ClickHouse.
// timeBucket10s и snowLogId исключены — они DEFAULT-колонки и вычисляются сервером.
type LogRow struct {
	LocalTime                time.Time         `ch:"localTime"`
	ProjectCode              string            `ch:"projectCode"`
	RisCode                  string            `ch:"risCode"`
	AppType                  string            `ch:"appType"`
	Level                    string            `ch:"level"`
	AppName                  string            `ch:"appName"`
	LevelInt                 uint32            `ch:"levelInt"`
	Text                     string            `ch:"text"`
	Stack                    string            `ch:"stack"`
	Namespace                string            `ch:"namespace"`
	SourceType               string            `ch:"source_type"`
	HostAddress              string            `ch:"hostAddress"`
	HostName                 string            `ch:"hostName"`
	PodName                  string            `ch:"podName"`
	TraceId                  string            `ch:"traceId"`
	EventId                  string            `ch:"eventId"`
	MessageId                string            `ch:"messageId"`
	CallId                   string            `ch:"callId"`
	ExtEventId               string            `ch:"extEventId"`
	TslgMdc                  string            `ch:"tslgMdc"`
	TslgOtherFields          string            `ch:"tslgOtherFields"`
	MdmId                    string            `ch:"mdmId"`
	SpanId                   string            `ch:"spanId"`
	MsgUID                   string            `ch:"msgUID"`
	RequestId                string            `ch:"requestId"`
	OperationId              string            `ch:"operationId"`
	SessionId                string            `ch:"sessionId"`
	RequestBody              string            `ch:"requestBody"`
	ResponseBody             string            `ch:"responseBody"`
	Environment              string            `ch:"environment"`
	Error                    string            `ch:"error"`
	IdAttributes             map[string]string `ch:"idAttributes"`
	LowCardinalityAttributes map[string]string `ch:"lowCardinalityAttributes"`
	MainAttributes           map[string]string `ch:"mainAttributes"`
	IntAttributes            map[string]uint64 `ch:"intAttributes"`
	ResourcesAttributes      map[string]string `ch:"resourcesAttributes"`
	OtherFields              map[string]string `ch:"otherFields"`
}

// Generate создаёт одну строку LogRow из конфигурационного блока.
// seq — глобальный порядковый номер строки в блоке (для плейсхолдера $(seq)).
func Generate(block *config.Block, seq int64) LogRow {
	row := LogRow{
		LocalTime:                time.Now(),
		ProjectCode:              block.ProjectCode,
		IdAttributes:             map[string]string{},
		LowCardinalityAttributes: map[string]string{},
		MainAttributes:           map[string]string{},
		IntAttributes:            map[string]uint64{},
		ResourcesAttributes:      map[string]string{},
		OtherFields:              map[string]string{},
	}

	for fieldName, rawValue := range block.Fields {
		switch fieldName {
		// ---- время ----
		case "localTime":
			row.LocalTime = ResolveTime(anyToString(rawValue))

		// ---- числовые ----
		case "levelInt":
			s := Resolve(anyToString(rawValue), seq)
			if n, err := strconv.ParseUint(s, 10, 32); err == nil {
				row.LevelInt = uint32(n)
			}

		// ---- Map-поля строковые ----
		case "mainAttributes":
			row.MainAttributes = resolveStringMap(rawValue, seq)
		case "idAttributes":
			row.IdAttributes = resolveStringMap(rawValue, seq)
		case "lowCardinalityAttributes":
			row.LowCardinalityAttributes = resolveStringMap(rawValue, seq)
		case "resourcesAttributes":
			row.ResourcesAttributes = resolveStringMap(rawValue, seq)
		case "otherFields":
			row.OtherFields = resolveStringMap(rawValue, seq)

		// ---- Map-поле uint64 ----
		case "intAttributes":
			row.IntAttributes = resolveUint64Map(rawValue, seq)

		// ---- строковые поля ----
		case "risCode":
			row.RisCode = Resolve(anyToString(rawValue), seq)
		case "appType":
			row.AppType = Resolve(anyToString(rawValue), seq)
		case "level":
			row.Level = Resolve(anyToString(rawValue), seq)
		case "appName":
			row.AppName = Resolve(anyToString(rawValue), seq)
		case "text":
			row.Text = Resolve(anyToString(rawValue), seq)
		case "stack":
			row.Stack = Resolve(anyToString(rawValue), seq)
		case "namespace":
			row.Namespace = Resolve(anyToString(rawValue), seq)
		case "source_type":
			row.SourceType = Resolve(anyToString(rawValue), seq)
		case "hostAddress":
			row.HostAddress = Resolve(anyToString(rawValue), seq)
		case "hostName":
			row.HostName = Resolve(anyToString(rawValue), seq)
		case "podName":
			row.PodName = Resolve(anyToString(rawValue), seq)
		case "traceId":
			row.TraceId = Resolve(anyToString(rawValue), seq)
		case "eventId":
			row.EventId = Resolve(anyToString(rawValue), seq)
		case "messageId":
			row.MessageId = Resolve(anyToString(rawValue), seq)
		case "callId":
			row.CallId = Resolve(anyToString(rawValue), seq)
		case "extEventId":
			row.ExtEventId = Resolve(anyToString(rawValue), seq)
		case "tslgMdc":
			row.TslgMdc = Resolve(anyToString(rawValue), seq)
		case "tslgOtherFields":
			row.TslgOtherFields = Resolve(anyToString(rawValue), seq)
		case "mdmId":
			row.MdmId = Resolve(anyToString(rawValue), seq)
		case "spanId":
			row.SpanId = Resolve(anyToString(rawValue), seq)
		case "msgUID":
			row.MsgUID = Resolve(anyToString(rawValue), seq)
		case "requestId":
			row.RequestId = Resolve(anyToString(rawValue), seq)
		case "operationId":
			row.OperationId = Resolve(anyToString(rawValue), seq)
		case "sessionId":
			row.SessionId = Resolve(anyToString(rawValue), seq)
		case "requestBody":
			row.RequestBody = Resolve(anyToString(rawValue), seq)
		case "responseBody":
			row.ResponseBody = Resolve(anyToString(rawValue), seq)
		case "environment":
			row.Environment = Resolve(anyToString(rawValue), seq)
		case "error":
			row.Error = Resolve(anyToString(rawValue), seq)
		}
	}

	return row
}

// Format возвращает читаемое представление строки для dry-run режима.
func Format(row LogRow) string {
	return fmt.Sprintf(
		"localTime=%-30s project=%-8s app=%-25s level=%-8s text=%.60s",
		row.LocalTime.Format("2006-01-02 15:04:05.000000"),
		row.ProjectCode,
		row.AppName,
		row.Level,
		row.Text,
	)
}

// ---- вспомогательные функции ----

// anyToString преобразует произвольное значение из YAML в строку.
func anyToString(v interface{}) string {
	switch t := v.(type) {
	case string:
		return t
	case int:
		return strconv.Itoa(t)
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	case nil:
		return ""
	default:
		return fmt.Sprintf("%v", t)
	}
}

// resolveStringMap разворачивает вложенную YAML-карту в map[string]string с разрешёнными плейсхолдерами.
func resolveStringMap(rawValue interface{}, seq int64) map[string]string {
	result := map[string]string{}
	m, ok := rawValue.(map[string]interface{})
	if !ok {
		return result
	}
	for k, v := range m {
		result[k] = Resolve(anyToString(v), seq)
	}
	return result
}

// resolveUint64Map разворачивает вложенную YAML-карту в map[string]uint64 с разрешёнными плейсхолдерами.
func resolveUint64Map(rawValue interface{}, seq int64) map[string]uint64 {
	result := map[string]uint64{}
	m, ok := rawValue.(map[string]interface{})
	if !ok {
		return result
	}
	for k, v := range m {
		s := Resolve(anyToString(v), seq)
		if n, err := strconv.ParseUint(s, 10, 64); err == nil {
			result[k] = n
		}
	}
	return result
}
