package internal

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Lenient readers for loosely typed JSON (decoded into interface{} values),
// shared by the TrueNAS and Unraid widgets. They never fail: a missing or
// mistyped value reads as the zero value. Numbers may arrive as JSON
// numbers or as numeric strings (GraphQL BigInt, some TrueNAS fields).

// jsonObject follows keys through nested objects and returns the object at
// the end of the path, or nil if any step is missing or not an object.
func jsonObject(m map[string]interface{}, keys ...string) map[string]interface{} {
	for _, key := range keys {
		next, ok := m[key].(map[string]interface{})
		if !ok {
			return nil
		}
		m = next
	}
	return m
}

func jsonString(v interface{}) string {
	s, _ := v.(string)
	return s
}

func jsonBool(v interface{}) bool {
	b, _ := v.(bool)
	return b
}

// jsonNumber reads a number, or a string holding one.
func jsonNumber(v interface{}) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case json.Number:
		f, err := n.Float64()
		return f, err == nil
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

func jsonFloat(v interface{}) float64 {
	n, _ := jsonNumber(v)
	return n
}

func jsonInt(v interface{}) int {
	return int(jsonFloat(v))
}

// jsonUint reads a non-negative whole number; negative values read as 0.
func jsonUint(v interface{}) uint64 {
	if n := jsonFloat(v); n > 0 {
		return uint64(n)
	}
	return 0
}
