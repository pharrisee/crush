package model

import (
	"context"
	"log/slog"
	"strings"

	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/crush/internal/message"
)

// promptHistoryLimit matches the LIMIT on the prompt history queries in the
// message service.
const promptHistoryLimit = 200

// promptHistoryLoadedMsg is sent when prompt history is loaded.
type promptHistoryLoadedMsg struct {
	messages []string
}

// loadPromptHistory loads user messages for history navigation. Both queries
// stop at the 200 most recent entries; recall only steps back one at a time.
func (m *UI) loadPromptHistory() tea.Cmd {
	return func() tea.Msg {
		ctx := context.Background()
		var messages []message.Message
		var err error

		if m.session != nil {
			messages, err = m.com.Workspace.ListUserMessages(ctx, m.session.ID)
		} else {
			messages, err = m.com.Workspace.ListAllUserMessages(ctx)
		}
		if err != nil {
			slog.Error("Failed to load prompt history", "error", err)
			return promptHistoryLoadedMsg{messages: nil}
		}

		texts := make([]string, 0, len(messages))
		for _, msg := range messages {
			texts = append(texts, promptHistoryEntries(msg)...)
		}
		return promptHistoryLoadedMsg{messages: texts}
	}
}

// promptHistoryEntries returns the history entries a stored user message
// contributes: its prompt text, or the bang commands it ran. Hidden
// continuations are skipped, as the user never typed them.
func promptHistoryEntries(msg message.Message) []string {
	var entries []string
	if text := msg.Content(); text.Text != "" && !text.Hidden {
		entries = append(entries, text.Text)
	}
	for _, sc := range msg.ShellCommands() {
		if sc.Command != "" {
			entries = append(entries, "!"+sc.Command)
		}
	}
	return entries
}

// recordPromptHistory puts a just-submitted prompt at the front of the
// history right away. The agent stores the message asynchronously, so a
// reload at submit time would race that write and leave the entry missing.
func (m *UI) recordPromptHistory(prompt string) {
	if prompt == "" {
		return
	}
	m.promptHistory.messages = append([]string{prompt}, m.promptHistory.messages...)
	m.promptHistory.pending = append([]string{prompt}, m.promptHistory.pending...)
	// Submitting ends any recall in progress; the next up arrow starts
	// again from the prompt that was just sent.
	m.promptHistory.index = -1
	m.promptHistory.draft = ""
	m.trimPromptHistory()
}

// confirmPromptHistory drops a submitted prompt from the pending list once
// the message shows up in the store, so a later reload does not duplicate it.
func (m *UI) confirmPromptHistory(prompt string) {
	// Pending prompts are newest first, so scan from the oldest.
	for i := len(m.promptHistory.pending) - 1; i >= 0; i-- {
		if m.promptHistory.pending[i] == prompt {
			m.promptHistory.pending = append(m.promptHistory.pending[:i], m.promptHistory.pending[i+1:]...)
			return
		}
	}
}

// applyPromptHistory replaces the history with what the store returned.
// Prompts submitted while the query ran are newer than anything it returned
// and are not stored yet, so they stay in front of the list.
func (m *UI) applyPromptHistory(messages []string) {
	merged := make([]string, 0, len(m.promptHistory.pending)+len(messages))
	merged = append(merged, m.promptHistory.pending...)
	merged = append(merged, messages...)
	m.promptHistory.messages = merged
	m.promptHistory.index = -1
	m.promptHistory.draft = ""
	m.trimPromptHistory()
}

func (m *UI) trimPromptHistory() {
	if len(m.promptHistory.messages) > promptHistoryLimit {
		m.promptHistory.messages = m.promptHistory.messages[:promptHistoryLimit]
	}
	if len(m.promptHistory.pending) > promptHistoryLimit {
		m.promptHistory.pending = m.promptHistory.pending[:promptHistoryLimit]
	}
}

// handleHistoryUp handles up arrow for history navigation.
func (m *UI) handleHistoryUp(msg tea.Msg) tea.Cmd {
	prevHeight := m.textarea.Height()
	// Navigate to older history entry from cursor position (0,0).
	if m.textarea.Length() == 0 || m.isAtEditorStart() {
		if m.historyPrev() {
			// we send this so that the textarea moves the view to the correct position
			// without this the cursor will show up in the wrong place.
			return m.updateTextareaWithPrevHeight(nil, prevHeight)
		}
	}

	// First move cursor to start before entering history.
	if m.textarea.Line() == 0 {
		m.textarea.CursorStart()
		return nil
	}

	// Let textarea handle normal cursor movement.
	return m.updateTextarea(msg)
}

// handleHistoryDown handles down arrow for history navigation.
func (m *UI) handleHistoryDown(msg tea.Msg) tea.Cmd {
	prevHeight := m.textarea.Height()
	// Navigate to newer history entry from end of text.
	if m.isAtEditorEnd() {
		if m.historyNext() {
			// we send this so that the textarea moves the view to the correct position
			// without this the cursor will show up in the wrong place.
			return m.updateTextareaWithPrevHeight(nil, prevHeight)
		}
	}

	// First move cursor to end before navigating history.
	if m.textarea.Line() == max(m.textarea.LineCount()-1, 0) {
		m.textarea.MoveToEnd()
		return m.updateTextarea(nil)
	}

	// Let textarea handle normal cursor movement.
	return m.updateTextarea(msg)
}

// handleHistoryEscape handles escape for exiting history navigation.
func (m *UI) handleHistoryEscape(msg tea.Msg) tea.Cmd {
	prevHeight := m.textarea.Height()
	// Return to current draft when browsing history.
	if m.promptHistory.index >= 0 {
		m.promptHistory.index = -1
		m.textarea.Reset()
		m.textarea.InsertString(m.promptHistory.draft)
		m.syncBangModeFromTextarea()
		return m.updateTextareaWithPrevHeight(nil, prevHeight)
	}

	// Let textarea handle escape normally.
	return m.updateTextarea(msg)
}

// updateHistoryDraft updates history state when text is modified.
func (m *UI) updateHistoryDraft(oldValue string) {
	if m.textarea.Value() != oldValue {
		m.promptHistory.draft = m.textarea.Value()
		m.promptHistory.index = -1
	}
}

// syncBangModeFromTextarea engages or disengages bang mode based on
// whether the current textarea value starts with "!". The "!" prefix
// is stripped when entering bang mode and re-added when leaving it so
// the visible text always reflects the correct state.
func (m *UI) syncBangModeFromTextarea() {
	val := m.textarea.Value()
	hasBang := strings.HasPrefix(val, "!")
	if hasBang {
		if !m.bangMode {
			m.bangMode = true
			m.bangWasEmpty = false
		}
		m.textarea.SetValue(strings.TrimPrefix(val, "!"))
		m.textarea.MoveToBegin()
	} else if m.bangMode {
		m.bangMode = false
		m.bangWasEmpty = false
	}
	m.setEditorPrompt(m.permModeCached())
}

// historyPrev changes the text area content to the previous message in the history
// it returns false if it could not find the previous message.
func (m *UI) historyPrev() bool {
	if len(m.promptHistory.messages) == 0 {
		return false
	}
	if m.promptHistory.index == -1 {
		m.promptHistory.draft = m.textarea.Value()
	}
	nextIndex := m.promptHistory.index + 1
	if nextIndex >= len(m.promptHistory.messages) {
		return false
	}
	m.promptHistory.index = nextIndex
	m.textarea.Reset()
	m.textarea.InsertString(m.promptHistory.messages[nextIndex])
	m.textarea.MoveToBegin()
	m.syncBangModeFromTextarea()
	return true
}

// historyNext changes the text area content to the next message in the history
// it returns false if it could not find the next message.
func (m *UI) historyNext() bool {
	if m.promptHistory.index < 0 {
		return false
	}
	nextIndex := m.promptHistory.index - 1
	if nextIndex < 0 {
		m.promptHistory.index = -1
		m.textarea.Reset()
		m.textarea.InsertString(m.promptHistory.draft)
		m.syncBangModeFromTextarea()
		return true
	}
	m.promptHistory.index = nextIndex
	m.textarea.Reset()
	m.textarea.InsertString(m.promptHistory.messages[nextIndex])
	m.syncBangModeFromTextarea()
	return true
}

// historyReset resets the history, but does not clear the message
// it just sets the current draft to empty and the position in the history.
func (m *UI) historyReset() {
	m.promptHistory.index = -1
	m.promptHistory.draft = ""
}

// isAtEditorStart returns true if we are at the 0 line and 0 col in the textarea.
func (m *UI) isAtEditorStart() bool {
	return m.textarea.Line() == 0 && m.textarea.LineInfo().ColumnOffset == 0
}

// isAtEditorEnd returns true if we are in the last line and the last column in the textarea.
func (m *UI) isAtEditorEnd() bool {
	lineCount := m.textarea.LineCount()
	if lineCount == 0 {
		return true
	}
	if m.textarea.Line() != lineCount-1 {
		return false
	}
	info := m.textarea.LineInfo()
	return info.CharOffset >= info.CharWidth-1 || info.CharWidth == 0
}
