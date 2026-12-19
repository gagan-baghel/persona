package assistantwire

// Sidebar is the manager's total for View All Chats. The containing field is optional for older peers; zero is not.
type Sidebar struct {
	UnarchivedChatCount int `json:"unarchived_chat_count"`
}

// SidebarEvent carries the current total without requiring another assistant snapshot read.
type SidebarEvent struct {
	Type    SettingsEventType `json:"type"`
	Manager ManagerID         `json:"manager"`
	Sidebar Sidebar           `json:"sidebar"`
}
