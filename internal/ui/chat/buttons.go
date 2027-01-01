package chat

import "github.com/one337/murmel/internal/i18n"

// FieldButton is a button in the message field the user can show or hide.
// The string is the key in the chat-buttons setting.
type FieldButton string

// The buttons in the message field.
const (
	ButtonBold      FieldButton = "bold"
	ButtonItalic    FieldButton = "italic"
	ButtonUnderline FieldButton = "underline"
	ButtonLists     FieldButton = "lists"
	ButtonEmoji     FieldButton = "emoji"
	ButtonImage     FieldButton = "image"
	ButtonTable     FieldButton = "table"
)

// FieldButtons lists the buttons in the order they stand in the field.
var FieldButtons = []FieldButton{
	ButtonBold, ButtonItalic, ButtonUnderline, ButtonLists,
	ButtonEmoji, ButtonImage, ButtonTable,
}

// ButtonDefault is whether a button shows unless the user changed it.
func ButtonDefault(b FieldButton) bool {
	switch b {
	case ButtonBold, ButtonItalic, ButtonEmoji, ButtonImage:
		return true
	}
	return false
}

// ButtonShown resolves a button against the stored overrides.
func ButtonShown(stored map[string]bool, b FieldButton) bool {
	if v, ok := stored[string(b)]; ok {
		return v
	}
	return ButtonDefault(b)
}

// ButtonLabel is the preferences title of a button.
func ButtonLabel(b FieldButton) string {
	switch b {
	case ButtonBold:
		return i18n.Tr("Bold")
	case ButtonItalic:
		return i18n.Tr("Italic")
	case ButtonUnderline:
		return i18n.Tr("Underline")
	case ButtonLists:
		return i18n.Tr("Lists")
	case ButtonEmoji:
		return i18n.Tr("Emoji")
	case ButtonImage:
		return i18n.Tr("Image")
	case ButtonTable:
		return i18n.Tr("Table")
	}
	return string(b)
}

// ButtonIcon is the icon of a button.
func ButtonIcon(b FieldButton) string {
	switch b {
	case ButtonBold:
		return "format-text-bold-symbolic"
	case ButtonItalic:
		return "format-text-italic-symbolic"
	case ButtonUnderline:
		return "format-text-underline-symbolic"
	case ButtonLists:
		return "view-list-bullet-symbolic"
	case ButtonEmoji:
		return "face-smile-symbolic"
	case ButtonImage:
		return "insert-image-symbolic"
	case ButtonTable:
		return "murmel-table-symbolic"
	}
	return ""
}
