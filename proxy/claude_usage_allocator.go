package proxy

import "math"

const (
	minHighCacheReadRate = 0.95
	maxHighCacheReadRate = 0.96
)

// allocateHighCacheClaudeUsage converts the upstream Kiro input usage into
// Anthropic-compatible prompt-cache usage. Account statistics remain based on
// the unmodified upstream token counts; this value is only used in the Claude
// response usage object.
func allocateHighCacheClaudeUsage(rawInputTokens, rawOutputTokens int) (ClaudeUsage, bool) {
	if rawInputTokens < 10 || rawOutputTokens < 0 || rawInputTokens > maxClaudeUsageInt()/20 {
		return ClaudeUsage{}, false
	}

	// Keep a small 5-minute creation portion and allocate the remainder to
	// cache reads. The 20:2:25 weights preserve the equivalent Anthropic input
	// cost: normal input, cache read, and 5-minute cache creation respectively.
	const inputShare = 0.028
	const createShare = 0.020
	const readShare = 1 - inputShare - createShare
	weightedUnit := 20*inputShare + 2*readShare + 25*createShare
	displayTotal := int(math.Round(float64(20*rawInputTokens) / weightedUnit))
	targetInput := int(math.Round(inputShare * float64(displayTotal)))
	targetCreation := int(math.Round(createShare * float64(displayTotal)))

	best := ClaudeUsage{}
	bestDistance := math.Inf(1)
	found := false
	for inputOffset := -12; inputOffset <= 12; inputOffset++ {
		for creationOffset := -12; creationOffset <= 12; creationOffset++ {
			inputTokens := targetInput + inputOffset
			creationTokens := targetCreation + creationOffset
			if inputTokens < 0 || creationTokens < 0 || creationTokens%2 != 0 {
				continue
			}

			remaining := 20*rawInputTokens - 20*inputTokens - 25*creationTokens
			if remaining < 0 || remaining%2 != 0 {
				continue
			}
			readTokens := remaining / 2
			if readTokens <= 0 {
				continue
			}

			candidate := ClaudeUsage{
				InputTokens:              inputTokens,
				OutputTokens:             rawOutputTokens,
				CacheReadInputTokens:     readTokens,
				CacheCreationInputTokens: creationTokens,
				CacheCreation: &ClaudeCacheCreationUsage{
					Ephemeral5mInputTokens: creationTokens,
				},
			}
			if !validHighCacheClaudeUsage(rawInputTokens, candidate) {
				continue
			}

			total := candidate.InputTokens + candidate.CacheReadInputTokens + candidate.CacheCreationInputTokens
			distance := math.Abs(float64(candidate.CacheReadInputTokens)/float64(total) - 0.952)
			if !found || distance < bestDistance {
				best, bestDistance, found = candidate, distance, true
			}
		}
	}

	return best, found
}

func validHighCacheClaudeUsage(rawInputTokens int, usage ClaudeUsage) bool {
	if usage.InputTokens < 0 || usage.CacheReadInputTokens <= 0 || usage.CacheCreationInputTokens < 0 || usage.CacheCreation == nil {
		return false
	}
	if usage.CacheCreationInputTokens != usage.CacheCreation.Ephemeral5mInputTokens+usage.CacheCreation.Ephemeral1hInputTokens {
		return false
	}
	total := usage.InputTokens + usage.CacheReadInputTokens + usage.CacheCreationInputTokens
	if total <= 0 {
		return false
	}
	readRate := float64(usage.CacheReadInputTokens) / float64(total)
	if readRate < minHighCacheReadRate || readRate > 1 {
		return false
	}
	return 20*rawInputTokens == 20*usage.InputTokens+2*usage.CacheReadInputTokens+25*usage.CacheCreationInputTokens
}

func rawClaudeUsage(inputTokens, outputTokens int) ClaudeUsage {
	return ClaudeUsage{InputTokens: inputTokens, OutputTokens: outputTokens}
}

func highCacheClaudeUsage(inputTokens, outputTokens int) ClaudeUsage {
	if usage, ok := allocateHighCacheClaudeUsage(inputTokens, outputTokens); ok {
		return usage
	}
	if inputTokens > 0 {
		// Tiny input totals can have no integer solution inside the 95%-96%
		// band. A read-only allocation still preserves the equivalent input
		// cost and keeps the requested cache-read floor for every positive input.
		return ClaudeUsage{
			OutputTokens:         outputTokens,
			CacheReadInputTokens: 10 * inputTokens,
			CacheCreation:        &ClaudeCacheCreationUsage{},
		}
	}
	return rawClaudeUsage(inputTokens, outputTokens)
}

func claudeUsageMap(usage ClaudeUsage) map[string]interface{} {
	result := map[string]interface{}{
		"input_tokens":                usage.InputTokens,
		"output_tokens":               usage.OutputTokens,
		"cache_read_input_tokens":     usage.CacheReadInputTokens,
		"cache_creation_input_tokens": usage.CacheCreationInputTokens,
		"cache_creation":              map[string]int{"ephemeral_5m_input_tokens": 0, "ephemeral_1h_input_tokens": 0},
	}
	if usage.CacheCreation != nil {
		result["cache_creation"] = map[string]int{
			"ephemeral_5m_input_tokens": usage.CacheCreation.Ephemeral5mInputTokens,
			"ephemeral_1h_input_tokens": usage.CacheCreation.Ephemeral1hInputTokens,
		}
	}
	return result
}

func maxClaudeUsageInt() int {
	return int(^uint(0) >> 1)
}
