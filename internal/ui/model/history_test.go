package model

import (
	"testing"

	"github.com/charmbracelet/crush/internal/config"
	"github.com/charmbracelet/crush/internal/message"
	"github.com/charmbracelet/crush/internal/permission"
	"github.com/charmbracelet/crush/internal/workspace"
	"github.com/stretchr/testify/require"
)

type historyWorkspace struct {
	workspace.Workspace
}

func (historyWorkspace) Config() *config.Config {
	return &config.Config{}
}

func (historyWorkspace) PermissionMode() permission.PermissionMode {
	return permission.PermissionModeNormal
}

func TestHistoryBangCommandStripsPrefixWhileAlreadyInBangMode(t *testing.T) {
	t.Parallel()

	u := newTestUI()
	u.com.Workspace = historyWorkspace{}
	u.promptHistory.messages = []string{"!echo one", "!echo two"}
	u.promptHistory.index = -1

	require.True(t, u.historyPrev())
	require.True(t, u.bangMode)
	require.Equal(t, "echo one", u.textarea.Value())

	require.True(t, u.historyPrev())
	require.True(t, u.bangMode)
	require.Equal(t, "echo two", u.textarea.Value())
}

// The store write happens after the agent accepts the run, so a submitted
// prompt has to be recallable before the reload that reads it back.
func TestSubmittedPromptIsRecallableOnFirstUp(t *testing.T) {
	m := newPendingUI(t)

	m.sendMessage("hello")

	require.True(t, m.historyPrev())
	require.Equal(t, "hello", m.textarea.Value())
}

// A reload that ran while a prompt was still unconfirmed must not drop it.
func TestPromptHistoryLoadKeepsUnconfirmedPrompts(t *testing.T) {
	m := newPendingUI(t)

	m.sendMessage("newest")
	m.applyPromptHistory([]string{"older"})

	require.Equal(t, []string{"newest", "older"}, m.promptHistory.messages)
}

// Once the store confirms the write the reload carries the prompt itself,
// so keeping the local copy would show it twice.
func TestPromptHistoryLoadDoesNotDuplicateConfirmedPrompts(t *testing.T) {
	m := newPendingUI(t)

	m.sendMessage("hello")
	m.confirmPromptHistory("hello")
	m.applyPromptHistory([]string{"hello", "older"})

	require.Equal(t, []string{"hello", "older"}, m.promptHistory.messages)
}

func TestPromptHistoryEntries(t *testing.T) {
	t.Parallel()

	hidden := message.Message{Parts: []message.ContentPart{
		message.TextContent{Text: "Implement the plan.", Hidden: true},
	}}
	require.Empty(t, promptHistoryEntries(hidden))

	bang := message.Message{Parts: []message.ContentPart{
		message.ShellCommand{Command: "echo hi"},
	}}
	require.Equal(t, []string{"!echo hi"}, promptHistoryEntries(bang))

	text := message.Message{Parts: []message.ContentPart{
		message.TextContent{Text: "hello"},
	}}
	require.Equal(t, []string{"hello"}, promptHistoryEntries(text))
}

func TestPromptHistoryIsCapped(t *testing.T) {
	m := newPendingUI(t)

	for i := range promptHistoryLimit + 10 {
		m.recordPromptHistory(string(rune('a' + i%26)))
	}

	require.Len(t, m.promptHistory.messages, promptHistoryLimit)
	require.Len(t, m.promptHistory.pending, promptHistoryLimit)
}
