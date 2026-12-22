package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/kinguard/kinguard/internal/family"
)

// TelegramNotifier delivers alerts through a bot to members who opted in.
// Without a bot token it writes to a local outbox instead (sandbox mode).
type TelegramNotifier struct {
	Token  string
	Outbox string // JSONL file used when Token is empty or member has no chat id
	mu     sync.Mutex
	client *http.Client
}

func NewTelegramNotifier(token, outbox string) *TelegramNotifier {
	return &TelegramNotifier{Token: token, Outbox: outbox, client: &http.Client{Timeout: 6 * time.Second}}
}

func (t *TelegramNotifier) Send(ctx context.Context, m *family.Member, text string) (string, error) {
	if t.Token == "" || m.TelegramChatID == "" {
		return "outbox", t.writeOutbox(ctx, m, text)
	}
	form := url.Values{"chat_id": {m.TelegramChatID}, "text": {text}, "disable_web_page_preview": {"true"}}
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.telegram.org/bot"+t.Token+"/sendMessage", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.client.Do(req)
	if err != nil {
		// Never include the request URL in errors: it contains the bot token.
		return "", fmt.Errorf("telegram send failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("telegram returned %d", resp.StatusCode)
	}
	return "telegram", nil
}

func (t *TelegramNotifier) writeOutbox(ctx context.Context, m *family.Member, text string) error {
	if err := ctx.Err(); err != nil {
		return err // cancelled by the kill switch, exactly as a network send would be
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if err := os.MkdirAll(filepath.Dir(t.Outbox), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(t.Outbox, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	line, _ := json.Marshal(map[string]string{"ts": time.Now().UTC().Format(time.RFC3339), "to": m.Name, "text": text})
	_, err = f.Write(append(line, '\n'))
	return err
}

// Ask sends a yes/no question. On Telegram it carries inline buttons whose
// callback data is "kg:<check_id>:yes|no"; in sandbox mode it goes to the outbox.
func (t *TelegramNotifier) Ask(ctx context.Context, m *family.Member, text, checkID string) (string, error) {
	if t.Token == "" || m.TelegramChatID == "" {
		return "outbox", t.writeOutbox(ctx, m, text+" (check "+checkID+")")
	}
	kb, _ := json.Marshal(map[string]any{"inline_keyboard": [][]map[string]string{{
		{"text": "Yes, it's real", "callback_data": "kg:" + checkID + ":yes"},
		{"text": "No, not them", "callback_data": "kg:" + checkID + ":no"},
	}}})
	form := url.Values{"chat_id": {m.TelegramChatID}, "text": {text}, "reply_markup": {string(kb)}}
	if err := t.post(ctx, "sendMessage", form); err != nil {
		return "", err
	}
	return "telegram", nil
}

// ApprovalAsker is implemented by notifiers that can attach Approve/Reject
// buttons to a prepared action.
type ApprovalAsker interface {
	AskApproval(ctx context.Context, m *family.Member, text, actionID string, rejectOnly bool) (channel string, err error)
}

// AskApproval sends an approval request; on Telegram the buttons carry
// "kga:<action_id>:approve|reject". With rejectOnly (guardians use passkeys
// now) there is no Approve button: approving needs a passkey signature, which
// a chat button cannot carry, while saying no is the safe direction.
func (t *TelegramNotifier) AskApproval(ctx context.Context, m *family.Member, text, actionID string, rejectOnly bool) (string, error) {
	if t.Token == "" || m.TelegramChatID == "" {
		return "outbox", t.writeOutbox(ctx, m, text+" (action "+actionID+")")
	}
	row := []map[string]string{{"text": "Reject", "callback_data": "kga:" + actionID + ":reject"}}
	if !rejectOnly {
		row = append([]map[string]string{{"text": "Approve freeze", "callback_data": "kga:" + actionID + ":approve"}}, row...)
	}
	kb, _ := json.Marshal(map[string]any{"inline_keyboard": [][]map[string]string{row}})
	form := url.Values{"chat_id": {m.TelegramChatID}, "text": {text}, "reply_markup": {string(kb)}}
	if err := t.post(ctx, "sendMessage", form); err != nil {
		return "", err
	}
	return "telegram", nil
}

func (t *TelegramNotifier) post(ctx context.Context, method string, form url.Values) error {
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
		"https://api.telegram.org/bot"+t.Token+"/"+method, strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := t.client.Do(req)
	if err != nil {
		return fmt.Errorf("telegram %s failed", method) // never echo the URL: it holds the token
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("telegram %s returned %d", method, resp.StatusCode)
	}
	return nil
}

// TelegramAnswer is a button press on a check question or an approval request.
type TelegramAnswer struct {
	Kind    string // check | approval
	CheckID string // check id, or action id for an approval
	Answer  string // yes | no, or approve | reject
	ChatID  string // who pressed it; the agent checks it is the member who was asked
}

// parseCallback reads button data; anything else is ignored.
func parseCallback(data string) (kind, id, answer string, ok bool) {
	parts := strings.Split(data, ":")
	if len(parts) != 3 {
		return "", "", "", false
	}
	switch {
	case parts[0] == "kg" && (parts[2] == "yes" || parts[2] == "no"):
		return "check", parts[1], parts[2], true
	case parts[0] == "kga" && (parts[2] == "approve" || parts[2] == "reject"):
		return "approval", parts[1], parts[2], true
	}
	return "", "", "", false
}

// PollAnswers long-polls getUpdates for button presses until ctx ends.
func (t *TelegramNotifier) PollAnswers(ctx context.Context, handle func(TelegramAnswer) string) {
	if t.Token == "" {
		return
	}
	poll := &http.Client{Timeout: 40 * time.Second}
	offset := 0
	for ctx.Err() == nil {
		form := url.Values{"timeout": {"25"}, "offset": {fmt.Sprint(offset)}, "allowed_updates": {`["callback_query"]`}}
		req, _ := http.NewRequestWithContext(ctx, http.MethodPost,
			"https://api.telegram.org/bot"+t.Token+"/getUpdates", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		resp, err := poll.Do(req)
		if err != nil {
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
			}
			continue
		}
		var body struct {
			Result []struct {
				UpdateID      int `json:"update_id"`
				CallbackQuery *struct {
					ID      string `json:"id"`
					Data    string `json:"data"`
					Message struct {
						Chat struct {
							ID int64 `json:"id"`
						} `json:"chat"`
					} `json:"message"`
				} `json:"callback_query"`
			} `json:"result"`
		}
		_ = json.NewDecoder(resp.Body).Decode(&body)
		_ = resp.Body.Close()
		for _, u := range body.Result {
			offset = u.UpdateID + 1
			cq := u.CallbackQuery
			if cq == nil {
				continue
			}
			kind, id, answer, ok := parseCallback(cq.Data)
			if !ok {
				continue
			}
			reply := handle(TelegramAnswer{Kind: kind, CheckID: id, Answer: answer, ChatID: fmt.Sprint(cq.Message.Chat.ID)})
			_ = t.post(ctx, "answerCallbackQuery", url.Values{"callback_query_id": {cq.ID}, "text": {reply}})
		}
	}
}
