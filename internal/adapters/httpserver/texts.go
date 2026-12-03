package httpserver

import (
	"strings"

	"github.com/lukislp/voice-bridge/internal/core"
	"github.com/lukislp/voice-bridge/internal/linking"
)

// texts are the page texts of one language. They name no app: the app's name comes from the
// profile.
type texts struct {
	Intro, Label, Placeholder, Continue, Retry string
	problems                                   map[linking.Problem]string
	addresses                                  map[core.AddressReason]string
	addressFallback                            string
}

// language picks German for an Accept-Language whose first entry is German, English otherwise.
func language(accept string) string {
	first, _, _ := strings.Cut(accept, ",")
	first, _, _ = strings.Cut(first, ";")
	first = strings.ToLower(strings.TrimSpace(first))
	if first == "de" || strings.HasPrefix(first, "de-") {
		return "de"
	}
	return "en"
}

func textsFor(lang string) texts {
	if lang == "de" {
		return german
	}
	return english
}

// message returns the text of a page's problem, or "".
func (t texts) message(p linking.Page) string {
	if p.Problem == linking.ProblemAddress {
		if m, ok := t.addresses[p.AddressReason]; ok {
			return m
		}
		return t.addressFallback
	}
	return t.problems[p.Problem]
}

var english = texts{
	Intro:       "Enter the address of your own server to link it with your voice assistant. You will sign in there next.",
	Label:       "Server address",
	Placeholder: "server.example.org",
	Continue:    "Continue",
	Retry:       "Try again",
	problems: map[linking.Problem]string{
		linking.ProblemBadRequest:   "This link request is invalid. Please start linking again from your voice assistant's app.",
		linking.ProblemUnreachable:  "Your server could not be reached. Check the address and that the server is online.",
		linking.ProblemNotAServer:   "A server answered at this address, but it does not support linking a voice assistant.",
		linking.ProblemDisabled:     "Voice assistants are switched off on this server. Please ask its operator.",
		linking.ProblemExpired:      "This link request has expired. Please start linking again from your voice assistant's app.",
		linking.ProblemServerFailed: "Your server did not complete the linking.",
		linking.ProblemUnavailable:  "Linking is not available right now. Please try again later.",
		linking.ProblemOtherBrowser: "This page was opened in another browser than the one that started the linking. Please start again from your voice assistant's app on this device.",
	},
	addresses: map[core.AddressReason]string{
		core.AddressEmpty:        "Please enter the address of your server.",
		core.AddressNotHTTPS:     "The address must use https.",
		core.AddressUserInfo:     "The address must not contain a user name or password.",
		core.AddressHasPath:      "Enter only the server's address, without a path, for example server.example.org.",
		core.AddressPort:         "This port is not supported. Your server must be reachable on the standard https port 443.",
		core.AddressIPLiteral:    "Enter the server's name, not an IP address.",
		core.AddressUnicode:      "Enter the name in its ASCII form (xn--...).",
		core.AddressReservedName: "This name is not reachable from the internet.",
		core.AddressNotPublic:    "This name points to an address that is not reachable from the internet.",
		core.AddressTooLong:      "The address is too long.",
		core.AddressHostSyntax:   "This is not a valid server name.",
		core.AddressDenied:       "This server cannot be linked.",
		core.AddressNotAllowed:   "This server cannot be linked.",
	},
	addressFallback: "This address is not valid.",
}

var german = texts{
	Intro:       "Gib die Adresse deines eigenen Servers ein, um ihn mit deinem Sprachassistenten zu verknüpfen. Danach meldest du dich dort an.",
	Label:       "Serveradresse",
	Placeholder: "server.example.org",
	Continue:    "Weiter",
	Retry:       "Erneut versuchen",
	problems: map[linking.Problem]string{
		linking.ProblemBadRequest:   "Diese Anfrage ist ungültig. Bitte starte die Verknüpfung erneut in der App deines Sprachassistenten.",
		linking.ProblemUnreachable:  "Dein Server war nicht erreichbar. Prüfe die Adresse und ob der Server online ist.",
		linking.ProblemNotAServer:   "Unter dieser Adresse antwortet ein Server, der die Verknüpfung mit einem Sprachassistenten nicht unterstützt.",
		linking.ProblemDisabled:     "Sprachassistenten sind auf diesem Server ausgeschaltet. Bitte wende dich an seinen Betreiber.",
		linking.ProblemExpired:      "Diese Anfrage ist abgelaufen. Bitte starte die Verknüpfung erneut in der App deines Sprachassistenten.",
		linking.ProblemServerFailed: "Dein Server hat die Verknüpfung nicht abgeschlossen.",
		linking.ProblemUnavailable:  "Die Verknüpfung ist gerade nicht möglich. Bitte versuche es später erneut.",
		linking.ProblemOtherBrowser: "Diese Seite wurde in einem anderen Browser geöffnet als dem, in dem die Verknüpfung begonnen hat. Bitte starte sie erneut in der App deines Sprachassistenten auf diesem Gerät.",
	},
	addresses: map[core.AddressReason]string{
		core.AddressEmpty:        "Bitte gib die Adresse deines Servers ein.",
		core.AddressNotHTTPS:     "Die Adresse muss https verwenden.",
		core.AddressUserInfo:     "Die Adresse darf keinen Benutzernamen und kein Passwort enthalten.",
		core.AddressHasPath:      "Gib nur die Adresse des Servers ein, ohne Pfad, zum Beispiel server.example.org.",
		core.AddressPort:         "Dieser Port wird nicht unterstützt. Dein Server muss über den https-Standardport 443 erreichbar sein.",
		core.AddressIPLiteral:    "Gib den Namen des Servers ein, keine IP-Adresse.",
		core.AddressUnicode:      "Gib den Namen in seiner ASCII-Form ein (xn--...).",
		core.AddressReservedName: "Dieser Name ist aus dem Internet nicht erreichbar.",
		core.AddressNotPublic:    "Dieser Name zeigt auf eine Adresse, die aus dem Internet nicht erreichbar ist.",
		core.AddressTooLong:      "Die Adresse ist zu lang.",
		core.AddressHostSyntax:   "Das ist kein gültiger Servername.",
		core.AddressDenied:       "Dieser Server kann nicht verknüpft werden.",
		core.AddressNotAllowed:   "Dieser Server kann nicht verknüpft werden.",
	},
	addressFallback: "Diese Adresse ist ungültig.",
}
