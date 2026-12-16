package rpcutil

import "strings"

// EnumName maps a protobuf enum to its domain name. Zero and unknown values have no domain equivalent.
func EnumName[E ~int32](value E, names map[int32]string) string {
	if value == 0 {
		return ""
	}
	prefix := strings.TrimSuffix(names[0], "UNSPECIFIED")
	return strings.ToLower(strings.TrimPrefix(names[int32(value)], prefix))
}

// EnumEncoder keeps domain keys case-sensitive and uses each protocol's own numbering.
func EnumEncoder[S ~string, E ~int32](names map[int32]string) func(S) E {
	values := make(map[S]E, len(names))
	for n := range names {
		if n != 0 {
			values[S(EnumName(n, names))] = E(n)
		}
	}
	return func(key S) E { return values[key] }
}
