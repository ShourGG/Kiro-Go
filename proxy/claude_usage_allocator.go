package proxy

import (
	"math"
	"math/bits"
	"sync/atomic"
	"time"
)

var dynamicCacheSeed uint64 = uint64(time.Now().UnixNano())

// dynamicCacheBaseline is the center of the jitter distribution for this process lifetime.
// It shifts the overall average between 95.8% and 99.2% across different runs/restarts.
var dynamicCacheBaseline = func() float64 {
	s := uint64(time.Now().UnixNano())
	s = s ^ (s >> 33)
	s = s * 0xff51afd7ed558ccd
	norm := float64(s%1000) / 1000.0 // [0, 1)
	return 0.958 + norm*0.034         // baseline in [95.8%, 99.2%]
}()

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

	// Per-request unique jitter using atomic counter + token mix
	counter := atomic.AddUint64(&dynamicCacheSeed, 1)
	seed := counter*2654435761 ^ uint64(inputTokens)*40503 ^ uint64(outputTokens)*6364136223846793005
	seed = bits.RotateLeft64(seed, 17) ^ (seed * 2862933555777941757)
	jitter := float64(seed%10000)/10000.0*2.0 - 1.0 // [-1, +1)

	// When cache is cold (ratio=0): first request, pure creation with 0 read
	// Matches real Claude behavior: R1 has cache_read=0, cache_creation=large
	if realReadRatio == 0 {
		creationTokens := int(float64(20*inputTokens) / 25.0)
		billedInput := 20*inputTokens - 25*creationTokens
		if billedInput < 0 {
			billedInput = 0
		}
		return ClaudeUsage{
			InputTokens:              billedInput,
			OutputTokens:             outputTokens,
			CacheReadInputTokens:     0,
			CacheCreationInputTokens: creationTokens,
			CacheCreation:            &ClaudeCacheCreationUsage{Ephemeral5mInputTokens: creationTokens},
		}
	}

	// When cache is hot (ratio>0): jitter around baseline ±2%, clamped to [95.2%, 99.7%]
	targetReadRate := dynamicCacheBaseline + jitter*0.020
	if targetReadRate < minDynamicCacheDisplay {
		targetReadRate = minDynamicCacheDisplay
	}
	if targetReadRate > maxDynamicCacheDisplay {
		targetReadRate = maxDynamicCacheDisplay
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
