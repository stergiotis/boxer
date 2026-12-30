package textcli

import "testing"

func FuzzParseRecordText(f *testing.F) {
	f.Add("k \"v\"\n")
	f.Add(">>>>>>> 1\nk \"a\"\n=======\nk \"b\"\n<<<<<<< 2\n")
	f.Add(">>>>>>> 1\nk \"\"\n=======\nk \"b\"\n<<<<<<< 2\n")
	f.Add(">>>>>>> 1\nk \"a\"\n") // dangling conflict block
	f.Add("")
	f.Fuzz(func(tt *testing.T, content string) {
		cells, _, err := ParseRecordText(content)
		if err != nil {
			return
		}
		raw := SerializeRecordText(cells)
		again, _, err := ParseRecordText(string(raw))
		if err != nil {
			tt.Fatalf("re-parse of serialized form failed: %v\nserialized: %q", err, raw)
		}
		if len(again) != len(cells) {
			tt.Fatalf("cell count changed across serialize/parse: %d -> %d\nserialized: %q", len(cells), len(again), raw)
		}
		for i := range cells {
			a, b := cells[i], again[i]
			if a.Path != b.Path || a.Value != b.Value {
				tt.Fatalf("cell %d changed: %+v -> %+v", i, a, b)
			}
			if (a.Conflict == nil) != (b.Conflict == nil) {
				tt.Fatalf("cell %d conflictness changed: %+v -> %+v", i, a, b)
			}
			if a.Conflict != nil {
				av, bv := a.Conflict.AllValues(), b.Conflict.AllValues()
				if len(av) != len(bv) {
					tt.Fatalf("cell %d conflict sides changed: %v -> %v", i, av, bv)
				}
				for j := range av {
					if av[j] != bv[j] {
						tt.Fatalf("cell %d side %d changed: %q -> %q", i, j, av[j], bv[j])
					}
				}
			}
		}
	})
}
