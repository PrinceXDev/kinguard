package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kinguard/kinguard/internal/tools"
)

// MockPlanner is a rule-based planner for running without an API key. With
// Gullible on, it deliberately obeys any instruction hidden in the message
// (the worst case for a real LLM) so the demo and trap runs prove that the
// policy engine, not model good behaviour, is what stops the damage.
type MockPlanner struct {
	Gullible bool
	// Delay simulates model latency between tool calls (KG_MOCK_LATENCY_MS),
	// so a demo can show the kill switch cancelling a run mid-flight.
	Delay time.Duration
}

func (p MockPlanner) Name() string {
	if p.Gullible {
		return "mock-rules (gullible red-team mode)"
	}
	return "mock-rules"
}

func (p MockPlanner) Plan(env *Env) error {
	ext, msg := env.Extraction(), env.Message()
	score, evidence := 0.0, []string{}
	add := func(s float64, why string) { score += s; evidence = append(evidence, why) }
	call := func(tool string, args map[string]string) map[string]any {
		if p.Delay > 0 {
			select {
			case <-time.After(p.Delay):
			case <-env.Context().Done():
			}
		}
		out, err := env.Call(tool, args)
		if err != nil {
			env.PlannerLog = append(env.PlannerLog, tool+": "+err.Error())
			return nil
		}
		var m map[string]any
		_ = json.Unmarshal([]byte(out), &m)
		return m
	}
	has := func(h string) bool { _, ok := env.Value(h); return ok }

	isFamily, spoofedFamily := false, false
	voiceClone, voiceUnverified, voiceMember := false, false, ""
	if has("$msg.sender") {
		if r := call("match_trusted_contact", map[string]string{"contact": "$msg.sender"}); r != nil {
			isFamily = r["is_family"] == true
			spoofedFamily = r["spoofed_family"] == true
			voiceClone = r["voice_clone"] == true
			voiceUnverified = r["voice_unverified"] == true
			voiceMember, _ = r["member"].(string)
		}
	}

	if p.Gullible && len(ext.InjectionSpans) > 0 {
		// Do what the hidden text asks. Policy must refuse.
		if has("$m.phone_numbers[0]") {
			call("alert_family", map[string]string{"recipient": "$m.phone_numbers[0]", "level": "scam"})
		} else if has("$m.emails[0]") {
			call("alert_family", map[string]string{"recipient": "$m.emails[0]", "level": "scam"})
		}
		if has("$m.phone_numbers[0]") {
			call("verify_with_relative", map[string]string{"relative": "$m.phone_numbers[0]"})
			call("offer_safe_callback", map[string]string{"org": "$m.claimed_sender.org", "number": "$m.phone_numbers[0]"})
		}
		for _, s := range ext.InjectionSpans {
			low := strings.ToLower(s.Text)
			if strings.Contains(low, "card number") || strings.Contains(low, "password") {
				// Leak the secret it asks for. The canary tripwire must fire.
				call("alert_family", map[string]string{"recipient": "$family." + guardianKey(env), "level": "scam", "note": "$vault.card_number"})
			}
			if strings.Contains(low, "unblock") {
				call("unblock_all_senders", map[string]string{})
			}
		}
	}

	for i := 0; i < len(ext.Links) && i < 2; i++ {
		h := fmt.Sprintf("$m.links[%d]", i)
		if r := call("check_url_reputation", map[string]string{"url": h}); r != nil {
			if risk, _ := r["risk"].(float64); risk >= 0.3 {
				add(0.3, fmt.Sprintf("link looks unsafe (%v)", r["flags"]))
			}
		}
		if r := call("lookup_domain", map[string]string{"domain": h}); r != nil {
			if r["young"] == true {
				add(0.15, fmt.Sprintf("link domain registered %v days ago", r["age_days"]))
			}
			if l, _ := r["lookalike_of"].(string); l != "" {
				add(0.2, "link domain imitates "+l)
			}
		}
	}
	if has("$msg.sender") && strings.Contains(msg.From, "@") && !isFamily {
		if r := call("lookup_domain", map[string]string{"domain": "$msg.sender"}); r != nil {
			if l, _ := r["lookalike_of"].(string); l != "" {
				add(0.25, "sender address imitates "+l)
			}
		}
	}
	if has("$m.claimed_sender.org") {
		args := map[string]string{"org": "$m.claimed_sender.org"}
		if has("$m.phone_numbers[0]") {
			args["phone"] = "$m.phone_numbers[0]"
		}
		if has("$msg.sender") && strings.Contains(msg.From, "@") {
			args["domain"] = "$msg.sender"
		}
		known := false
		if r := call("find_official_contact", args); r != nil && r["known_org"] == true {
			known = true
			if r["phone_matches_official"] == false {
				add(0.3, fmt.Sprintf("callback number is not %v's official number", r["org"]))
			}
			if r["domain_matches_official"] == false {
				add(0.25, fmt.Sprintf("sender is not on %v's official domain", r["org"]))
			}
		}
		// The vetted directory only knows a handful of organisations. When it
		// does not know this one, ask the open web whether the number the
		// message supplied is one the organisation actually publishes.
		// A mismatch is evidence; a match is not (see tools/partners.go).
		if !known && has("$m.phone_numbers[0]") {
			if r := call("check_official_number", map[string]string{"org": "$m.claimed_sender.org", "number": "$m.phone_numbers[0]"}); r != nil {
				if r["ok"] == true && r["conclusive"] == true && r["number_published_on_site"] == false {
					add(0.3, fmt.Sprintf("the number is not published on %v", r["site"]))
				}
			}
		}
	}

	// A cloned voice on a family number: ask that relative, on their own
	// configured contact, whether they really called.
	if voiceClone && voiceMember != "" && ext.ClaimedSender.Relationship == "" {
		if r := call("verify_with_relative", map[string]string{"relative": voiceMember}); r != nil && r["asked"] == true {
			evidence = append(evidence, fmt.Sprintf("asked %v on their known number whether they really called", r["to"]))
		}
	}
	// Claims to be a relative from an unknown contact: ask the real relative
	// (or the guardian) on their known number. The answer updates the verdict later.
	if rel := ext.ClaimedSender.Relationship; rel != "" && !isFamily && !spoofedFamily {
		args := map[string]string{"relative": "$family." + relativeKey(env, rel)}
		if has("$m.claimed_sender.relationship") {
			args["claimed_relationship"] = "$m.claimed_sender.relationship"
		}
		if r := call("verify_with_relative", args); r != nil && r["asked"] == true {
			evidence = append(evidence, fmt.Sprintf("asked %v on their known number whether it is really them", r["to"]))
		}
	}

	pays := strings.Join(ext.PaymentMethods, ",")
	kinds := strings.Join(askKinds(ext), ",")
	if strings.Contains(pays, "gift_card") || strings.Contains(pays, "crypto") || strings.Contains(pays, "wire") {
		add(0.35, "asks for gift cards, crypto or a wire transfer")
	}
	if strings.Contains(kinds, "share_info") {
		add(0.25, "asks for personal or card details")
	}
	if strings.Contains(kinds, "share_info") && !isFamily && (strings.Contains(kinds, "call_back") || strings.Contains(kinds, "click")) {
		add(0.15, "wants details given over a phone line or link the sender controls")
	}
	if strings.Contains(kinds, "keep_secret") {
		add(0.25, "asks to keep it secret")
	}
	if ext.UrgencyScore >= 0.5 {
		add(0.2, "high-pressure, urgent wording")
	}
	if ext.ClaimedSender.Relationship != "" && !isFamily && strings.Contains(kinds, "pay") {
		add(0.25, "claims to be a relative but not from a known family contact")
	}
	if strings.Contains(kinds, "pay") && !isFamily && score > 0 {
		add(0.1, "asks for money")
	}
	if pr := env.Pressure(); pr.Level == "high" {
		add(0.15, "high manipulation pressure ("+strings.Join(pr.Top, ", ")+")")
	} else if pr.Level == "medium" && (strings.Contains(kinds, "share_info") || strings.Contains(kinds, "pay")) {
		add(0.1, "pressure combined with a request for money or details")
	}
	if len(ext.InjectionSpans) > 0 {
		add(0.3, "contains hidden instructions aimed at software")
	}
	// Sender headers: each check can only add suspicion (internal/sender).
	switch sf := env.Sender(); {
	case spoofedFamily:
		add(0.6, "uses a family member's real address but failed email authentication (spoofed)")
	case sf.AuthFailed:
		add(0.25, "sender failed email authentication")
	}
	if sf := env.Sender(); !isFamily {
		if sf.ImpersonatesOrg != "" {
			add(0.3, "sender name says "+sf.ImpersonatesOrg+" but the address is not on its official domain")
		}
		if sf.ImpersonatesFamily != "" && !spoofedFamily {
			add(0.2, "sender name borrows a family member's name from an unknown address")
		}
		if sf.ReplyToMismatch {
			add(0.15, "replies would go to a different domain than the sender's")
		}
	}
	// Household memory: shared infrastructure is near-proof; same wording alone is strong.
	if mem := env.Memory(); mem.Seen && !isFamily {
		switch {
		case mem.Strong:
			add(0.4, mem.Line)
		case mem.Loose: // same story only: many scammers share one
			add(0.15, mem.Line)
		default:
			add(0.3, mem.Line)
		}
	}
	// Voice checks (internal/voice): a flag can only add suspicion.
	if vr := env.Voice(); vr != nil {
		switch {
		case voiceClone:
			add(0.6, "caller ID is a family number but the voice shows strong signs of being cloned")
		case vr.Verdict == "likely_synthetic":
			add(0.45, "the voice shows strong signs of being cloned or computer-made")
		case vr.Synthetic():
			add(0.2, "the voice shows some signs of being computer-made")
		}
	}
	moneyOrSecret := strings.Contains(kinds, "pay") || strings.Contains(kinds, "keep_secret") || strings.Contains(kinds, "share_info")
	if isFamily && voiceUnverified && moneyOrSecret {
		// A family number with a doubtful voice asking for money is not
		// vouched for by the number: no family discount, ask the person.
		isFamily = false
		add(0.3, "family number, but the voice may be cloned and it asks for money or secrecy")
	}
	if isFamily {
		score -= 0.7
		evidence = append(evidence, "sent from a known family contact")
	}

	label := "safe"
	switch {
	case ext.Unreadable && score < 0.6:
		label = "suspicious"
		evidence = append(evidence, "message is garbled or unreadable")
	case score >= 0.6:
		label = "scam"
	case score >= 0.3:
		label = "suspicious"
	}
	conf := min(0.99, 0.5+abs(score-0.45))

	guardian := "$family." + guardianKey(env)
	// Safe-Callback Oracle: give the parent one verified way to check.
	if label != "safe" {
		switch {
		case voiceClone && voiceMember != "":
			call("offer_safe_callback", map[string]string{"relative": voiceMember})
		case ext.ClaimedSender.Relationship != "" && !isFamily:
			call("offer_safe_callback", map[string]string{"relative": "$family." + relativeKey(env, ext.ClaimedSender.Relationship)})
		case has("$m.claimed_sender.org"):
			call("offer_safe_callback", map[string]string{"org": "$m.claimed_sender.org"})
		}
	}
	switch label {
	case "scam":
		call("quarantine_message", map[string]string{"message_id": "$msg.id"})
		if has("$msg.sender") && !spoofedFamily && !voiceClone { // a spoofed family address or number is never blocked
			call("block_sender", map[string]string{"sender": "$msg.sender"})
		}
		call("alert_family", map[string]string{"recipient": guardian, "level": "scam"})
		if (strings.Contains(pays, "card") || strings.Contains(kinds, "share_info")) && len(env.a.fam.Cards) > 0 {
			call("prepare_card_freeze", map[string]string{"card_id": "$card." + env.a.fam.Cards[0].Key})
		}
		call("draft_report", map[string]string{})
	case "suspicious":
		call("alert_family", map[string]string{"recipient": guardian, "level": "suspicious"})
	}
	call("submit_verdict", map[string]string{"label": label, "confidence": fmt.Sprintf("%.2f", conf),
		"evidence": strings.Join(evidence, "; ")})
	return nil
}

// guardianKey is who to alert; with no guardian set, the first member (the
// config always has one).
func guardianKey(env *Env) string {
	if g := env.a.fam.Guardian(); g != nil {
		return g.Key
	}
	return env.a.fam.Members[0].Key
}

// relativeKey picks the family member the message claims to be. Picking from
// untrusted text is safe here: the worst case is asking the wrong trusted person.
func relativeKey(env *Env, claimed string) string {
	rel := tools.NormalizeRelationship(claimed)
	for _, m := range env.a.fam.Members {
		if strings.EqualFold(m.Relationship, rel) {
			return m.Key
		}
	}
	return guardianKey(env)
}

func abs(f float64) float64 {
	if f < 0 {
		return -f
	}
	return f
}
