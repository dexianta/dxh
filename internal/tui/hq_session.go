package tui

import "strings"

// Translate legacy backend diagnostics into the labels used in chat.
var hqErrorLabels = strings.NewReplacer(
	"HQ history", "topic history",
	"HQ topic", "topic",
	"HQ entry", "topic entry",
)

func hqErrorMessage(err error) string {
	return hqErrorLabels.Replace(err.Error())
}
