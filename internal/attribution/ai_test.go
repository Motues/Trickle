package attribution

import "testing"

func TestDetectAITraffic(t *testing.T) {
	cases := []struct {
		name   string
		ref    string
		utm    string
		medium string
		goog   string
		ad     string
		want   Result
	}{
		{name: "referrer", ref: "chatgpt.com", want: Result{Provider: "ChatGPT", Channel: ChannelAssistant, Detection: DetectionReferrer}},
		{name: "subdomain referrer", ref: "www.perplexity.ai", want: Result{Provider: "Perplexity", Channel: ChannelAssistant, Detection: DetectionReferrer}},
		{name: "case insensitive referrer", ref: "CHAT.DeepSeek.COM", want: Result{Provider: "DeepSeek", Channel: ChannelAssistant, Detection: DetectionReferrer}},
		{name: "referrer and same utm", ref: "claude.ai", utm: "claude", want: Result{Provider: "Claude", Channel: ChannelAssistant, Detection: DetectionReferrerUTM}},
		{name: "conflicting utm credits referrer", ref: "claude.ai", utm: "chatgpt", want: Result{Provider: "Claude", Channel: ChannelAssistant, Detection: DetectionConflictingUTM}},
		{name: "utm source without referrer", utm: "chatgpt.com", want: Result{Provider: "ChatGPT", Channel: ChannelAssistant, Detection: DetectionUTM}},
		{name: "unknown referrer blocks utm source", ref: "news.ycombinator.com", utm: "chatgpt", want: Result{}},
		{name: "unrecognized utm is not ai", utm: "newsletter", want: Result{}},
		{name: "google ai tag", ref: "google.com", goog: "ai-uk", want: Result{Provider: "Google", Channel: ChannelSearch, Detection: DetectionGoogleTag}},
		{name: "google non-ai tag", ref: "google.com", goog: "web", want: Result{}},
		{name: "google ai tag without referrer", goog: "ai-us", want: Result{Provider: "Google", Channel: ChannelSearch, Detection: DetectionGoogleTag}},
		{name: "chatgpt ad reference", ad: "1", want: Result{Provider: "ChatGPT", Channel: ChannelPaid, Detection: DetectionAdReference}},
		{name: "paid ai by medium", ref: "chatgpt.com", medium: "cpc", want: Result{Provider: "ChatGPT", Channel: ChannelPaid, Detection: DetectionReferrer}},
		{name: "paid utm source", utm: "perplexity", medium: "paid-social", want: Result{Provider: "Perplexity", Channel: ChannelPaid, Detection: DetectionUTM}},
		{name: "gemini is assistant", ref: "gemini.google.com", want: Result{Provider: "Gemini", Channel: ChannelAssistant, Detection: DetectionReferrer}},
		{name: "notebooklm provider", ref: "notebooklm.google.com", want: Result{Provider: "NotebookLM", Channel: ChannelAssistant, Detection: DetectionReferrer}},
		{name: "kimi provider", utm: "kimi.moonshot.cn", want: Result{Provider: "Kimi", Channel: ChannelAssistant, Detection: DetectionUTM}},
		{name: "qwen provider", utm: "qwen", want: Result{Provider: "Qwen", Channel: ChannelAssistant, Detection: DetectionUTM}},
		{name: "meta ai provider", utm: "metaai", want: Result{Provider: "Meta AI", Channel: ChannelAssistant, Detection: DetectionUTM}},
		{name: "le chat provider", utm: "lechat", want: Result{Provider: "Le Chat", Channel: ChannelAssistant, Detection: DetectionUTM}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := Detect(tc.ref, tc.utm, tc.medium, tc.goog, tc.ad)
			if got != tc.want {
				t.Fatalf("Detect(%q,%q,%q,%q,%q) = %+v, want %+v", tc.ref, tc.utm, tc.medium, tc.goog, tc.ad, got, tc.want)
			}
		})
	}
}
