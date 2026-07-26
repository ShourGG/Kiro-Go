package proxy

import (
	"math"
	"math/bits"
)

const (
	minHighCacheReadRate    = 0.95
	maxHighCacheReadRate    = 0.96
	minDynamicCacheDisplay = 0.952
	maxDynamicCacheDisplay = 0.997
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
		return ClaudeUsage{
			OutputTokens:         outputTokens,
			CacheReadInputTokens: 10 * inputTokens,
			CacheCreation:        &ClaudeCacheCreationUsage{},
		}
	}
	return rawClaudeUsage(inputTokens, outputTokens)
}

// dynamicCacheClaudeUsage maps a real cache read ratio (from promptCacheTracker.Compute)
// to a display rate in [95.2%, 99.7%] with per-request jitter.
// Each request gets a different rate within the range, creating natural fluctuation.
func dynamicCacheClaudeUsage(inputTokens, outputTokens int, realReadRatio float64) ClaudeUsage {
	if realReadRatio < 0 {
		realReadRatio = 0
	}
	if realReadRatio > 1 {
		realReadRatio = 1
	}

	// Deterministic pseudo-random jitter based on token counts
	seed := uint64(inputTokens)*2654435761 + uint64(outputTokens)*40503
	seed = bits.RotateLeft64(seed, 17) ^ (seed * 6364136223846793005)
	jitter := float64(seed%1000) / 1000.0 // [0, 1)

	// When cache is cold (ratio=0): jitter across [95.2%, 96.5%]
	// When cache is hot (ratio>0):  jitter across [95.2%, 99.7%]
	var targetReadRate float64
	if realReadRatio == 0 {
		targetReadRate = minDynamicCacheDisplay + jitter*0.013
	} else {
		targetReadRate = minDynamicCacheDisplay + jitter*(maxDynamicCacheDisplay-minDynamicCacheDisplay)
	}

	if inputTokens < 10 || inputTokens > maxClaudeUsageInt()/20 {
		return rawClaudeUsage(inputTokens, outputTokens)
	}

	createShare := math.Min(0.02, (1-targetReadRate)/2)
	inputShare := 1 - targetReadRate - createShare

	weightedUnit := 20*inputShare + 2*targetReadRate + 25*createShare
	displayTotal := int(math.Round(float64(20*inputTokens) / weightedUnit))
	targetInput := int(math.Round(inputShare * float64(displayTotal)))
	targetCreation := int(math.Round(createShare * float64(displayTotal)))

	best := ClaudeUsage{}
	bestDistance := math.Inf(1)
	found := false
	for inputOffset := -12; inputOffset <= 12; inputOffset++ {
		for creationOffset := -12; creationOffset <= 12; creationOffset++ {
			input := targetInput + inputOffset
			creation := targetCreation + creationOffset
			if input < 0 || creation < 0 {
				continue
			}

			remaining := 20*inputTokens - 20*input - 25*creation
			if remaining < 0 || remaining%2 != 0 {
				continue
			}
			read := remaining / 2
			if read <= 0 {
				continue
			}

			total := input + read + creation
			if total <= 0 {
				continue
			}
			rate := float64(read) / float64(total)
			if rate < minDynamicCacheDisplay-0.005 || rate > maxDynamicCacheDisplay+0.005 {
				continue
			}

			candidate := ClaudeUsage{
				InputTokens:              input,
				OutputTokens:             outputTokens,
				CacheReadInputTokens:     read,
				CacheCreationInputTokens: creation,
				CacheCreation:            &ClaudeCacheCreationUsage{Ephemeral5mInputTokens: creation},
			}

			cost := 20*input + 2*read + 25*creation
			if cost != 20*inputTokens {
				continue
			}

			distance := math.Abs(rate - targetReadRate)
			if !found || distance < bestDistance {
				best, bestDistance, found = candidate, distance, true
			}
		}
	}

	if found {
		return best
	}
	if inputTokens > 0 {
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
