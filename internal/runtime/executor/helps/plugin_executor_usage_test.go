package helps

import (
	"testing"

	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/usage"
)

func TestMergeStreamUsageDetailPreservesInteractionsCacheAndReasoningSemantics(t *testing.T) {
	t.Parallel()

	initialPayload := []byte(`{"usage":{"input_tokens":100,"cache_read_tokens":20,"output_tokens":0,"reasoning_tokens":0,"total_tokens":100}}`)
	finalPayload := []byte(`{"usage":{"input_tokens":100,"cache_read_tokens":20,"output_tokens":30,"reasoning_tokens":10,"total_tokens":140}}`)

	initial := ParseInteractionsUsage(initialPayload)
	final := ParseInteractionsUsage(finalPayload)

	for _, tc := range []struct {
		name   string
		merged usage.Detail
	}{
		{
			name:   "cumulative initial and final snapshots",
			merged: MergeStreamUsageDetail(initial, final),
		},
		{
			name:   "identical final snapshots",
			merged: MergeStreamUsageDetail(final, final),
		},
		{
			name: "partial delta snapshot after initial input snapshot",
			merged: MergeStreamUsageDetail(
				initial,
				ParseInteractionsUsage([]byte(`{"usage":{"output_tokens":30,"reasoning_tokens":10}}`)),
			),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			got := tc.merged
			if got.InputTokens != 100 || got.CacheReadTokens != 20 || got.OutputTokens != 30 || got.ReasoningTokens != 10 || got.TotalTokens != 140 {
				t.Fatalf("detail = %+v, want input=100 cache_read=20 output=30 reasoning=10 total=140", got)
			}
			tb := got.TokenBreakdown
			if !tb.Valid() || tb.Quality != usage.TokenAccountingQualityComplete {
				t.Fatalf("token breakdown = %+v, want valid complete breakdown", tb)
			}
			if tb.TotalTokens != 140 ||
				tb.Input.TotalTokens != 100 ||
				tb.Input.UncachedTokens != 80 ||
				tb.Input.CacheReadTokens != 20 ||
				tb.Input.CacheWriteTokens != 0 ||
				tb.Output.TotalTokens != 40 ||
				tb.Output.NonReasoningTokens != 30 ||
				tb.Output.ReasoningTokens != 10 {
				t.Fatalf("token breakdown = %+v, want total=140 input=(100/80/20/0) output=(40/30/10)", tb)
			}
		})
	}
}

func TestMergeStreamUsageDetailKeepsInconsistentClaudeDeltaInconsistent(t *testing.T) {
	t.Parallel()

	initial := ParseClaudeUsage([]byte(`{"usage":{"input_tokens":100,"cache_read_input_tokens":20,"output_tokens":0}}`))
	delta := ParseClaudeUsage([]byte(`{"usage":{"cache_read_input_tokens":20,"output_tokens":10,"output_tokens_details":{"thinking_tokens":20}}}`))

	merged := MergeStreamUsageDetail(initial, delta)
	if !merged.TokenBreakdown.Valid() || merged.TokenBreakdown.Quality != usage.TokenAccountingQualityInconsistent {
		t.Fatalf("token breakdown = %+v, want valid inconsistent breakdown", merged.TokenBreakdown)
	}
}
