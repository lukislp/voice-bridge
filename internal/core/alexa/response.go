package alexa

import (
	"encoding/json"
	"unicode/utf8"
)

// Limits of a response (Alexa: output speech and card text of at most 8,000 characters).
const (
	maxSpeechChars    = 8000
	maxCardTitleChars = 200
	maxCardChars      = 8000
)

// Response is what the bridge answers.
type Response struct {
	// Speech is spoken as plain text; "" speaks nothing.
	Speech string
	// Reprompt is spoken when the user stays silent; it keeps the session open.
	Reprompt string
	// Card is a simple card, or nil.
	Card *SimpleCard
	// LinkAccount shows the account-linking card instead of Card.
	LinkAccount bool
	// EndSession closes the session.
	EndSession bool
}

// SimpleCard is a card with a title and a text.
type SimpleCard struct {
	Title   string
	Content string
}

type outputSpeech struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

type card struct {
	Type    string `json:"type"`
	Title   string `json:"title,omitempty"`
	Content string `json:"content,omitempty"`
}

type reprompt struct {
	OutputSpeech outputSpeech `json:"outputSpeech"`
}

type responseBody struct {
	OutputSpeech     *outputSpeech `json:"outputSpeech,omitempty"`
	Card             *card         `json:"card,omitempty"`
	Reprompt         *reprompt     `json:"reprompt,omitempty"`
	ShouldEndSession *bool         `json:"shouldEndSession,omitempty"`
}

type envelopeOut struct {
	Version  string       `json:"version"`
	Response responseBody `json:"response"`
}

// truncate cuts s to at most n characters, never inside a UTF-8 sequence.
func truncate(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	r := []rune(s)
	return string(r[:n])
}

// Render builds the JSON of a response. Speech is plain text, so nothing a server returns
// can inject markup.
func Render(r Response) ([]byte, error) {
	var b responseBody
	if r.Speech != "" {
		b.OutputSpeech = &outputSpeech{Type: "PlainText", Text: truncate(r.Speech, maxSpeechChars)}
	}
	switch {
	case r.LinkAccount:
		b.Card = &card{Type: "LinkAccount"}
	case r.Card != nil:
		b.Card = &card{Type: "Simple", Title: truncate(r.Card.Title, maxCardTitleChars), Content: truncate(r.Card.Content, maxCardChars)}
	}
	end := r.EndSession
	if r.Reprompt != "" && !end {
		b.Reprompt = &reprompt{OutputSpeech: outputSpeech{Type: "PlainText", Text: truncate(r.Reprompt, maxSpeechChars)}}
	}
	b.ShouldEndSession = &end
	return json.Marshal(envelopeOut{Version: Version, Response: b})
}

// RenderEmpty builds the empty response a SessionEndedRequest or an exception report gets.
func RenderEmpty() []byte { return []byte(`{"version":"1.0","response":{}}`) }
