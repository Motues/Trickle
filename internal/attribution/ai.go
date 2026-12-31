// Package attribution holds the server-side rules that classify referred
// traffic. Keeping the provider table in one auditable place means collection,
// migration backfill and reporting agree on every provider.
package attribution

import "strings"

// AI report channels. The main channel report uses LLM only for AI assistants;
// AI search and paid AI follow the existing Organic Search / paid rules.
const (
	ChannelAssistant = "AI assistant"
	ChannelSearch    = "AI search"
	ChannelPaid      = "Paid AI"
)

// How an AI visit was detected. These values are stored in the database and
// exposed in the report breakdown.
const (
	DetectionReferrer       = "referrer"
	DetectionUTM            = "utm_source"
	DetectionReferrerUTM    = "referrer_utm"
	DetectionConflictingUTM = "conflicting_utm"
	DetectionGoogleTag      = "google_tag"
	DetectionAdReference    = "ad_reference"
)

// Result is the derived attribution for one visit entry. Empty fields mean the
// visit is not recognized as AI traffic.
type Result struct {
	Provider  string
	Channel   string
	Detection string
}

type providerRule struct {
	name    string
	domains []string
	utm     []string
	// search marks providers whose links belong to the AI search channel
	// (Google AI features identified by googsrc). Gemini's answer links remain
	// assistant links, matching the provider table's intent.
}

// providerRules is the audited provider table from Umami's AI traffic docs
// (13 providers, case-insensitive referrer domains with subdomain support and
// exact utm_source values).
var providerRules = []providerRule{
	{name: "ChatGPT", domains: []string{"chatgpt.com", "chat.openai.com"}, utm: []string{"chatgpt.com", "chat.openai.com", "chatgpt"}},
	{name: "Claude", domains: []string{"claude.ai"}, utm: []string{"claude.ai", "claude"}},
	{name: "Copilot", domains: []string{"copilot.microsoft.com"}, utm: []string{"copilot.microsoft.com", "copilot"}},
	{name: "DeepSeek", domains: []string{"chat.deepseek.com"}, utm: []string{"chat.deepseek.com", "deepseek"}},
	{name: "Doubao", domains: []string{"doubao.com"}, utm: []string{"doubao.com", "doubao"}},
	{name: "Gemini", domains: []string{"gemini.google.com", "bard.google.com"}, utm: []string{"gemini.google.com", "bard.google.com", "gemini"}},
	{name: "Grok", domains: []string{"grok.com"}, utm: []string{"grok.com", "grok"}},
	{name: "Kimi", domains: []string{"kimi.com", "kimi.moonshot.cn"}, utm: []string{"kimi.com", "kimi.moonshot.cn", "kimi"}},
	{name: "Le Chat", domains: []string{"chat.mistral.ai"}, utm: []string{"chat.mistral.ai", "lechat"}},
	{name: "Meta AI", domains: []string{"meta.ai"}, utm: []string{"meta.ai", "metaai"}},
	{name: "NotebookLM", domains: []string{"notebooklm.google.com"}, utm: []string{"notebooklm.google.com", "notebooklm"}},
	{name: "Perplexity", domains: []string{"perplexity.ai"}, utm: []string{"perplexity.ai", "perplexity"}},
	{name: "Qwen", domains: []string{"chat.qwen.ai", "chat.qwenlm.ai"}, utm: []string{"chat.qwen.ai", "chat.qwenlm.ai", "qwen"}},
}

func normalizeHost(raw string) string {
	host := strings.ToLower(strings.TrimSpace(raw))
	host = strings.TrimSuffix(host, ".")
	return host
}

func providerForReferrer(domain string) string {
	host := normalizeHost(domain)
	if host == "" {
		return ""
	}
	for _, rule := range providerRules {
		for _, candidate := range rule.domains {
			if host == candidate || strings.HasSuffix(host, "."+candidate) {
				return rule.name
			}
		}
	}
	return ""
}

func providerForUTM(raw string) string {
	value := strings.ToLower(strings.TrimSpace(raw))
	if value == "" {
		return ""
	}
	for _, rule := range providerRules {
		for _, candidate := range rule.utm {
			if value == candidate {
				return rule.name
			}
		}
	}
	return ""
}

// isPaidMedium mirrors the paid-medium vocabulary used by the channel report.
func isPaidMedium(medium string) bool {
	switch strings.ToLower(strings.TrimSpace(medium)) {
	case "cpc", "ppc", "paid", "paidsearch", "paid-search", "sem", "paid_search",
		"display", "banner", "interstitial", "cpm",
		"paid-social", "paidsocial", "paid_social":
		return true
	default:
		return false
	}
}

// Detect applies the AI attribution precedence for one visit entry:
// known AI referrer > Google AI tag > ChatGPT ad reference > utm_source when
// there is no referrer. Googsrc/oppref are supplemental markers. Missing
// markers are never synthesized.
func Detect(referrerDomain, utmSource, utmMedium, googleSrc, oppRef string) Result {
	refProvider := providerForReferrer(referrerDomain)
	utmProvider := providerForUTM(utmSource)
	paid := isPaidMedium(utmMedium)

	if refProvider != "" {
		detection := DetectionReferrer
		switch {
		case utmProvider == refProvider:
			detection = DetectionReferrerUTM
		case utmProvider != "":
			detection = DetectionConflictingUTM
		}
		channel := ChannelAssistant
		if paid {
			channel = ChannelPaid
		}
		return Result{Provider: refProvider, Channel: channel, Detection: detection}
	}

	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(googleSrc)), "ai-") {
		channel := ChannelSearch
		if paid {
			channel = ChannelPaid
		}
		return Result{Provider: "Google", Channel: channel, Detection: DetectionGoogleTag}
	}
	if strings.TrimSpace(oppRef) != "" {
		return Result{Provider: "ChatGPT", Channel: ChannelPaid, Detection: DetectionAdReference}
	}
	if normalizeHost(referrerDomain) == "" && utmProvider != "" {
		channel := ChannelAssistant
		if paid {
			channel = ChannelPaid
		}
		return Result{Provider: utmProvider, Channel: channel, Detection: DetectionUTM}
	}
	return Result{}
}

// GoogleTag returns the googsrc value only when it marks an AI click. It is
// used by the counterfactual tests and backfill callers that already parsed the
// query string.
func IsGoogleAITag(value string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "ai-")
}
