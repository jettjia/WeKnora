package ontology

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	dbReadMaxValueBytes  = 256 << 10
	dbReadMaxResultBytes = 2 << 20
)

var errDBReadResultBudget = errors.New("database read result exceeds the safe response budget")

// This bounds retained application results, not server scan cost or driver
// prefetch allocations. Unknown driver value types fail closed, without calling
// their String/MarshalJSON methods (which may themselves allocate without bound).
func dbReadValueBytes(value any) (int, error) {
	var n int
	switch v := value.(type) {
	case nil:
		return 4, nil
	case string:
		n = len(v)
	case []byte:
		n = len(v)
	case bool, int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64, time.Time:
		raw, err := json.Marshal(v)
		if err != nil {
			return 0, errDBReadResultBudget
		}
		return len(raw), nil
	default:
		return 0, errDBReadResultBudget
	}
	if n > dbReadMaxValueBytes {
		return 0, errDBReadResultBudget
	}
	// Bound JSON escaping as well as raw UTF-8 bytes. Database []byte values are
	// returned as strings by scanDBRead, so measure their exact public encoding.
	var text string
	if v, ok := value.(string); ok {
		text = v
	} else {
		text = string(value.([]byte))
	}
	raw, err := json.Marshal(text)
	if err != nil || len(raw) > dbReadMaxValueBytes {
		return 0, errDBReadResultBudget
	}
	return len(raw), nil
}

func dbReadBudgetColumns(columns []string) (int, error) {
	total := 2
	if len(columns) > dbReadMaxResultBytes/2 {
		return 0, errDBReadResultBudget
	}
	for _, column := range columns {
		n, err := dbReadValueBytes(column)
		if err != nil {
			return 0, err
		}
		total += n + 1
		if total > dbReadMaxResultBytes {
			return 0, errDBReadResultBudget
		}
	}
	return total, nil
}
