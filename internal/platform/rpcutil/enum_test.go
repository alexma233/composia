package rpcutil

import "testing"

func TestEnumMapping(t *testing.T) {
	names := map[int32]string{0: "TASK_TYPE_UNSPECIFIED", 20: "TASK_TYPE_MIGRATE_ROLLBACK"}
	encode := EnumEncoder[string, int32](names)
	if encode("migrate_rollback") != 20 || encode("MIGRATE_ROLLBACK") != 0 || encode("unknown") != 0 {
		t.Fatal("only exact domain values should map to nonzero enum numbers")
	}
	for _, n := range []int32{0, 19, -1} {
		if got := EnumName(n, names); got != "" {
			t.Fatalf("EnumName(%d) = %q", n, got)
		}
	}
}
