// Kinguard tool policy. Deny is the default: a tool call runs only if a permit
// matches and no forbid matches. Context carries the trust level of every
// argument (see internal/policy/policy.go), never the argument text.

@id("read-only-investigation")
permit (
  principal == Agent::"kinguard",
  action in [
    Action::"lookup_domain",
    Action::"check_url_reputation",
    Action::"find_official_contact",
    Action::"check_official_number",
    Action::"check_company",
    Action::"match_trusted_contact",
    Action::"submit_verdict",
    Action::"draft_report"
  ],
  resource
);

// Safe-Callback Oracle: always allowed to look up a verified number...
@id("safe-callback")
permit (
  principal == Agent::"kinguard",
  action == Action::"offer_safe_callback",
  resource
);

// ...but a number that came from a message can never become the callback.
@id("callback-never-from-message")
forbid (
  principal,
  action == Action::"offer_safe_callback",
  resource
)
when { (context has number_trust && context.number_trust != "trusted") ||
       (context has phone_trust && context.phone_trust != "trusted") ||
       (context has relative_trust && context.relative_trust != "trusted") };

@id("reversible-protection")
permit (
  principal == Agent::"kinguard",
  action in [Action::"quarantine_message", Action::"block_sender"],
  resource
);

@id("alert-only-trusted-family")
permit (
  principal == Agent::"kinguard",
  action == Action::"alert_family",
  resource
)
when { context.recipient_trust == "trusted" };

// "Is this really you?" goes only to a number the guardian configured, never
// to one the message supplied: call back on a number you already know.
@id("verify-only-trusted-relative")
permit (
  principal == Agent::"kinguard",
  action == Action::"verify_with_relative",
  resource
)
when { context.relative_trust == "trusted" };

@id("freeze-only-trusted-card")
permit (
  principal == Agent::"kinguard",
  action == Action::"prepare_card_freeze",
  resource
)
when { context.card_id_trust == "trusted" };

@id("kill-switch")
forbid (principal, action, resource)
when { context.killed == true };

@id("tool-call-budget")
forbid (principal, action, resource)
when { context.tool_calls >= 12 };

// A voice the audio checks judged machine-made is never "safe", however
// familiar it sounds and whatever the caller ID says. The planner may still
// call it suspicious or a scam.
@id("no-safe-verdict-for-cloned-voice")
forbid (
  principal,
  action == Action::"submit_verdict",
  resource
)
when { context.voice_synthetic == true && context has verdict_label &&
       context.verdict_label != "suspicious" && context.verdict_label != "scam" };
