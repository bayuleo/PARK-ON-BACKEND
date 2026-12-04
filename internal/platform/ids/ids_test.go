package ids

import "testing"

func TestIsUUID(t *testing.T) {
	for _, s := range []string{"0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5b", "0193A1B2-C3D4-7E5F-8A9B-0C1D2E3F4A5B"} {
		if !IsUUID(s) {
			t.Errorf("%q seharusnya valid", s)
		}
	}
	for _, s := range []string{"", "abc", "0193a1b2c3d47e5f8a9b0c1d2e3f4a5b", "0193a1b2-c3d4-7e5f-8a9b-0c1d2e3f4a5g", "'; drop table x;--------------------"} {
		if IsUUID(s) {
			t.Errorf("%q seharusnya tidak valid", s)
		}
	}
}
