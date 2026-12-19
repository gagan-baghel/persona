package taskapp

import (
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/textfmt"
)

func PersonalTodoHandoffInput(in modapi.PersonalTodoHandoffRequest) (string, db.PersonalTodoHandoff, string, error) {
	text := strings.TrimSpace(in.Text)
	to := db.PersonalTodoHandoff{Kind: string(modapi.PersonalTodoHandoffMain)}
	key := "main\n" + text
	if in.Session == nil {
		if text == "" {
			return "", to, "", modapi.ErrPersonalTodoInvalid
		}
	} else {
		to.MachineID = strings.TrimSpace(in.Session.MachineID)
		to.SessionID = strings.TrimSpace(in.Session.SessionID)
		to.Kind, to.Title = string(in.Kind), textfmt.Clip(textfmt.OneLine(in.Title), 80)
		if text != "" || to.MachineID == "" || to.SessionID == "" ||
			(in.Kind != modapi.PersonalTodoHandoffConversation && in.Kind != modapi.PersonalTodoHandoffAgent) ||
			strings.ContainsAny(to.MachineID+to.SessionID+to.Title, "\x00\r\n") {
			return "", to, "", modapi.ErrPersonalTodoInvalid
		}
		key = "record\n" + to.MachineID + "\n" + to.SessionID + "\n" + to.Kind
	}
	return text, to, key, nil
}

func RenderPersonalTodoHandoff(item modapi.PersonalTodo, text string, lang i18n.Lang) (string, error) {
	data := struct {
		ID        modapi.PersonalTodoID     `json:"personal_todo_id"`
		Title     string                    `json:"title"`
		Section   string                    `json:"section"`
		DueAt     modapi.PersonalTodoTime   `json:"due_at"`
		DueDate   string                    `json:"due_date"`
		Notes     string                    `json:"notes"`
		Open      []modapi.PersonalTodoStep `json:"open_checklist"`
		Completed []modapi.PersonalTodoStep `json:"completed_checklist"`
	}{
		ID: item.ID, Title: item.Title, Section: item.Section, DueAt: item.DueAt, DueDate: item.DueDate, Notes: item.Notes,
		Open: []modapi.PersonalTodoStep{}, Completed: []modapi.PersonalTodoStep{},
	}
	for _, step := range item.Checklist {
		if step.Done {
			data.Completed = append(data.Completed, step)
		} else {
			data.Open = append(data.Open, step)
		}
	}
	raw, err := json.MarshalIndent(data, "", "  ")
	if err != nil {
		return "", err
	}
	return prompts.RenderPersonalTodoHandoff(prompts.PersonalTodoHandoff{
		Lang: string(lang), Title: textfmt.Clip(textfmt.OneLine(item.Title), 80), Details: string(raw), Text: text,
	}), nil
}
