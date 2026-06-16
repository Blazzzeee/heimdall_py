package bot

import "testing"

func TestNormalizeAgentHost(t *testing.T) {
	cases := map[string]string{
		"nixos":            "http://nixos:8001",
		"10.0.0.5":         "http://10.0.0.5:8001",
		"10.0.0.5:9000":    "http://10.0.0.5:9000",
		"http://host:8001": "http://host:8001",
		"https://host":     "https://host",
		"":                 "",
	}
	for in, want := range cases {
		if got := normalizeAgentHost(in); got != want {
			t.Errorf("normalizeAgentHost(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestStatusEmoji(t *testing.T) {
	if statusEmoji("success") == statusEmoji("failed") {
		t.Fatal("distinct statuses should map to distinct emoji")
	}
	if statusEmoji("totally-unknown") != "❓" {
		t.Fatalf("unknown status emoji = %q", statusEmoji("totally-unknown"))
	}
}

func TestCoerceID(t *testing.T) {
	if got := coerceID("123"); got != "123" {
		t.Errorf("string id = %q", got)
	}
	if got := coerceID(float64(456)); got != "456" {
		t.Errorf("float id = %q", got)
	}
	if got := coerceID(nil); got != "" {
		t.Errorf("nil id = %q", got)
	}
}

func TestOpEmbedFields(t *testing.T) {
	op := map[string]any{
		"id": "op-1", "type": "deploy", "status": "success",
		"service": "api", "version": "v1", "message": "done",
	}
	embed := opEmbed(op)
	if embed.Title == "" || embed.Color != colorGreen {
		t.Fatalf("embed = %+v", embed)
	}
	if embed.Footer == nil || embed.Footer.Text != "op_id: op-1" {
		t.Fatalf("footer = %+v", embed.Footer)
	}
}
