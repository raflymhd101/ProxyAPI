package helps

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

func TestStreamUsageBufferPreservesMeasurementsAcrossObservations(t *testing.T) {
	t.Parallel()

	var buf StreamUsageBuffer
	buf.ObserveMeasurements([]usage.Measurement{
		{Name: "workbuddy:credits", Value: usage.Float64Ptr(0.01), Unit: "credits"},
	})
	if _, ok := buf.Detail(); ok {
		t.Fatal("ObserveMeasurements must not mark token Detail() as observed")
	}
	buf.Observe(usage.Detail{
		InputTokens:  11,
		OutputTokens: 7,
		TotalTokens:  18,
	}, true)
	buf.ObserveMeasurements([]usage.Measurement{
		{Name: "workbuddy:credits", Value: usage.Float64Ptr(0.03), Unit: "credits"},
		{Name: "workbuddy:requests", Value: usage.Float64Ptr(1), Unit: "requests"},
	})

	detail, ok := buf.Detail()
	if !ok {
		t.Fatal("buf.Detail() = false, want true")
	}
	if detail.InputTokens != 11 || detail.OutputTokens != 7 || detail.TotalTokens != 18 {
		t.Fatalf("tokens = %+v, want 11/7/18", detail)
	}
	gotMeasurements := buf.Measurements()
	if len(gotMeasurements) != 2 {
		t.Fatalf("len(Measurements) = %d, want 2: %+v", len(gotMeasurements), gotMeasurements)
	}
	if gotMeasurements[0].Name != "workbuddy:credits" || *gotMeasurements[0].Value != 0.03 {
		t.Fatalf("Measurements[0] = %+v, want workbuddy:credits=0.03", gotMeasurements[0])
	}
	if gotMeasurements[1].Name != "workbuddy:requests" || *gotMeasurements[1].Value != 1 {
		t.Fatalf("Measurements[1] = %+v, want workbuddy:requests=1", gotMeasurements[1])
	}
	pubDetail := buf.publishDetail()
	if pubDetail.InputTokens != 11 || len(pubDetail.MeasurementSlice()) != 2 {
		t.Fatalf("publishDetail = %+v, want tokens and 2 measurements", pubDetail)
	}
}
