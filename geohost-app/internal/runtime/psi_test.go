package runtime

import "testing"

func TestParsePSIAndAdmission(t *testing.T) {
	raw := "some avg10=12.50 avg60=3.20 avg300=1.00 total=100\nfull avg10=18.20 avg60=2.00 avg300=0.50 total=50\n"
	some10, some60, full10 := ParsePSI(raw)
	if some10 != 12.5 || some60 != 3.2 || full10 != 18.2 {
		t.Fatalf("unexpected PSI parse: some10=%v some60=%v full10=%v", some10, some60, full10)
	}
	res := EvaluateBuildAdmission(PressureSnapshot{
		Available:    true,
		MemSomeAvg10: some10,
		MemFullAvg10: full10,
		DiskFreeBytes: 10 * 1024 * 1024 * 1024,
	}, 2*1024*1024*1024)
	if res.AdmitBuilds {
		t.Fatalf("expected build shedding when MemFullAvg10=18.2")
	}

	ok := EvaluateBuildAdmission(PressureSnapshot{
		Available:    true,
		MemSomeAvg10: 1.0,
		MemFullAvg10: 0.2,
		CPUSomeAvg10: 12.0,
		DiskFreeBytes: 10 * 1024 * 1024 * 1024,
		DiskFreeMB:   10240,
	}, 2*1024*1024*1024)
	if !ok.AdmitBuilds {
		t.Fatalf("expected healthy host to admit builds, got: %s", ok.AdmissionReason)
	}
}
