// Package templates contains the data structures for user-created templates.
package templates

import "github.com/Aftab700/knock/internal/responses"

type Rule struct {
	Protocol   string           `json:"protocol"`
	Expression string           `json:"expression"`
	Response   responses.Config `json:"response"`
}

type Template struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Category    string `json:"category"`
	Description string `json:"description"`
	Usage       string `json:"usage"`
	Rule        Rule   `json:"rule"`
}
