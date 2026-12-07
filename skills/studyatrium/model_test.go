package studyatrium

import (
	"bytes"
	"encoding/json"
	"go/parser"
	"go/token"
	"image"
	_ "image/png" // registers the PNG decoder for image.DecodeConfig
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/lukislp/voice-bridge/skills/studyatrium/texts"
)

var modelLocales = []string{"de-DE", "en-US", "en-GB"}

type slotDef struct {
	Name string `json:"name"`
	Type string `json:"type"`
}

type intentDef struct {
	Name    string    `json:"name"`
	Slots   []slotDef `json:"slots"`
	Samples []string  `json:"samples"`
}

type typeValue struct {
	ID   string `json:"id"`
	Name struct {
		Value    string   `json:"value"`
		Synonyms []string `json:"synonyms"`
	} `json:"name"`
}

type model struct {
	InteractionModel struct {
		LanguageModel struct {
			InvocationName string      `json:"invocationName"`
			Intents        []intentDef `json:"intents"`
			Types          []struct {
				Name   string      `json:"name"`
				Values []typeValue `json:"values"`
			} `json:"types"`
		} `json:"languageModel"`
	} `json:"interactionModel"`
}

// dialogModel is the dialog part of an interaction model: the slots Alexa elicits itself, with
// their prompts and the slot samples an answer to a prompt is matched against.
type dialogModel struct {
	InteractionModel struct {
		LanguageModel struct {
			Intents []struct {
				Name  string `json:"name"`
				Slots []struct {
					Name    string   `json:"name"`
					Type    string   `json:"type"`
					Samples []string `json:"samples"`
				} `json:"slots"`
			} `json:"intents"`
		} `json:"languageModel"`
		Dialog struct {
			DelegationStrategy string `json:"delegationStrategy"`
			Intents            []struct {
				Name               string `json:"name"`
				DelegationStrategy string `json:"delegationStrategy"`
				Slots              []struct {
					Name                string `json:"name"`
					Type                string `json:"type"`
					ElicitationRequired bool   `json:"elicitationRequired"`
					Prompts             struct {
						Elicitation string `json:"elicitation"`
					} `json:"prompts"`
				} `json:"slots"`
			} `json:"intents"`
		} `json:"dialog"`
		Prompts []struct {
			ID         string `json:"id"`
			Variations []struct {
				Type  string `json:"type"`
				Value string `json:"value"`
			} `json:"variations"`
		} `json:"prompts"`
	} `json:"interactionModel"`
}

// elicitedSlots are the slots Alexa asks for itself (auto delegation), by intent, with the text
// of the skill that asks the same question when the slot still arrives empty.
var elicitedSlots = map[string]struct {
	slot string
	ask  func(*texts.Texts) string
}{
	"SearchNotesIntent": {"SearchQuery", func(t *texts.Texts) string { return t.SearchNotesAsk }},
	"CreateNoteIntent":  {"NoteContent", func(t *texts.Texts) string { return t.CreateNoteAsk }},
}

// TestDialogModel keeps the dialog model consistent: in every locale exactly the slots of
// elicitedSlots are elicited by Alexa (auto delegation for their intents only), each with a
// prompt that exists, says what the skill's own question says, and slot samples that let a bare
// answer fill the slot.
func TestDialogModel(t *testing.T) {
	for _, locale := range modelLocales {
		t.Run(locale, func(t *testing.T) {
			var m dialogModel
			readJSON(t, filepath.Join("skill-package", "interactionModels", "custom", locale+".json"), &m)
			im := m.InteractionModel
			tx := texts.For(locale)

			// Auto delegation only where a slot is elicited: every other intent keeps its
			// requests going to the skill.
			if im.Dialog.DelegationStrategy != "SKILL_RESPONSE" {
				t.Errorf("skill delegation strategy = %q, want SKILL_RESPONSE", im.Dialog.DelegationStrategy)
			}
			prompts := map[string]string{}
			for _, p := range im.Prompts {
				if _, dup := prompts[p.ID]; dup {
					t.Errorf("prompt %s is defined twice", p.ID)
				}
				if len(p.Variations) == 0 {
					t.Errorf("prompt %s has no variation", p.ID)
					continue
				}
				for _, v := range p.Variations {
					if v.Type != "PlainText" || strings.TrimSpace(v.Value) == "" {
						t.Errorf("prompt %s has the variation %+v", p.ID, v)
					}
				}
				prompts[p.ID] = p.Variations[0].Value
			}

			used := map[string]bool{}
			seen := map[string]bool{}
			for _, in := range im.Dialog.Intents {
				want, ok := elicitedSlots[in.Name]
				if !ok {
					t.Errorf("dialog intent %s is not in elicitedSlots", in.Name)
					continue
				}
				seen[in.Name] = true
				if in.DelegationStrategy != "ALWAYS" {
					t.Errorf("%s delegation strategy = %q, want ALWAYS", in.Name, in.DelegationStrategy)
				}
				if len(in.Slots) != 1 || in.Slots[0].Name != want.slot || !in.Slots[0].ElicitationRequired {
					t.Errorf("%s dialog slots = %+v, want %s elicited", in.Name, in.Slots, want.slot)
					continue
				}
				id := in.Slots[0].Prompts.Elicitation
				used[id] = true
				text, ok := prompts[id]
				switch {
				case !ok:
					t.Errorf("%s.%s: elicitation prompt %q does not exist", in.Name, want.slot, id)
				case text != want.ask(tx):
					t.Errorf("%s.%s: prompt %q differs from the skill's question %q", in.Name, want.slot, text, want.ask(tx))
				}
				checkSlotSamples(t, im.LanguageModel.Intents, in.Name, want.slot, in.Slots[0].Type)
			}
			for name := range elicitedSlots {
				if !seen[name] {
					t.Errorf("%s has no dialog model", name)
				}
			}
			for id := range prompts {
				if !used[id] {
					t.Errorf("prompt %s is used by no slot", id)
				}
			}
		})
	}
}

// checkSlotSamples asserts that the elicited slot exists in the language model with the dialog's
// type and has slot samples, each with the slot (Amazon allows a slot sample without a carrier
// phrase for AMAZON.SearchQuery, unlike an intent sample).
func checkSlotSamples(t *testing.T, intents []struct {
	Name  string `json:"name"`
	Slots []struct {
		Name    string   `json:"name"`
		Type    string   `json:"type"`
		Samples []string `json:"samples"`
	} `json:"slots"`
}, intent, slot, typ string) {
	t.Helper()
	for _, in := range intents {
		if in.Name != intent {
			continue
		}
		for _, s := range in.Slots {
			if s.Name != slot {
				continue
			}
			if s.Type != typ {
				t.Errorf("%s.%s: type %s in the language model, %s in the dialog", intent, slot, s.Type, typ)
			}
			if len(s.Samples) == 0 {
				t.Errorf("%s.%s has no slot samples: a bare answer would not fill it", intent, slot)
			}
			for _, sample := range s.Samples {
				refs := slotRef.FindAllStringSubmatch(sample, -1)
				if len(refs) != 1 || refs[0][1] != slot {
					t.Errorf("%s.%s: slot sample %q must contain exactly {%s}", intent, slot, sample, slot)
				}
				if !sampleChars.MatchString(slotRef.ReplaceAllString(sample, "x")) {
					t.Errorf("%s.%s: slot sample %q has characters Alexa does not accept", intent, slot, sample)
				}
			}
			return
		}
	}
	t.Errorf("the language model has no slot %s.%s", intent, slot)
}

func readJSON(t *testing.T, path string, into any) {
	t.Helper()
	raw, err := os.ReadFile(path) //nolint:gosec // a path below the skill package
	if err != nil {
		t.Fatal(err)
	}
	if bytes.HasPrefix(raw, []byte{0xEF, 0xBB, 0xBF}) {
		t.Errorf("%s starts with a byte order mark", path)
	}
	if err := json.Unmarshal(raw, into); err != nil {
		t.Fatalf("%s: %v", path, err)
	}
}

func loadModel(t *testing.T, locale string) model {
	t.Helper()
	var m model
	readJSON(t, filepath.Join("skill-package", "interactionModels", "custom", locale+".json"), &m)
	return m
}

// slotsOfIntents are the slots the Go handlers read, by intent.
var slotsOfIntents = map[string][]string{
	"StudyTimeIntent":       {"TimePeriod"},
	"ProgramProgressIntent": {"ProgramName"},
	"SearchNotesIntent":     {"SearchQuery"},
	"CreateNoteIntent":      {"NoteContent"},
}

// requiredBuiltIns are the built-in intents every model has. Yes and No answer the follow-up
// question every answer ends with ("Anything else?").
var requiredBuiltIns = []string{
	"AMAZON.CancelIntent", "AMAZON.HelpIntent", "AMAZON.StopIntent", "AMAZON.FallbackIntent", "AMAZON.NavigateHomeIntent",
	"AMAZON.YesIntent", "AMAZON.NoIntent",
}

// closingPhrases are answers to "Anything else?" that are neither yes nor no; they must end the
// session, so they are samples of AMAZON.StopIntent.
var closingPhrases = map[string][]string{
	"de": {"danke", "das wars", "nichts mehr"},
	"en": {"thanks", "thank you", "nothing", "no thanks"},
}

func TestTheFollowupQuestionHasItsAnswers(t *testing.T) {
	for _, locale := range modelLocales {
		lm := loadModel(t, locale).InteractionModel.LanguageModel
		var stop []string
		for _, in := range lm.Intents {
			if in.Name == "AMAZON.StopIntent" {
				stop = in.Samples
			}
		}
		for _, phrase := range closingPhrases[locale[:2]] {
			if !slices.ContainsFunc(stop, func(s string) bool { return strings.EqualFold(s, phrase) }) {
				t.Errorf("%s: %q is no sample of AMAZON.StopIntent", locale, phrase)
			}
		}
		// The handlers: no ends the session like stop, yes asks again.
		tx := texts.For(locale)
		if no := run(t, intent("AMAZON.NoIntent", locale, nil), newServer(nil)); !no.EndSession || no.Speech != tx.Goodbye {
			t.Errorf("%s: no = %+v", locale, no)
		}
		if yes := run(t, intent("AMAZON.YesIntent", locale, nil), newServer(nil)); yes.EndSession || yes.Reprompt == "" {
			t.Errorf("%s: yes = %+v", locale, yes)
		}
	}
}

func TestInteractionModelsMatchTheHandlers(t *testing.T) {
	var handled []string
	for name := range handlers {
		handled = append(handled, name)
	}
	sort.Strings(handled)

	var reference map[string][]slotDef
	for _, locale := range modelLocales {
		t.Run(locale, func(t *testing.T) {
			lm := loadModel(t, locale).InteractionModel.LanguageModel
			if lm.InvocationName != "study atrium" {
				t.Errorf("invocation name = %q", lm.InvocationName)
			}

			var names []string
			slots := map[string][]slotDef{}
			for _, in := range lm.Intents {
				names = append(names, in.Name)
				slots[in.Name] = in.Slots
			}
			sort.Strings(names)
			if !slices.Equal(names, handled) {
				t.Errorf("model intents %v\nhandled intents %v", names, handled)
			}
			for _, b := range requiredBuiltIns {
				if !slices.Contains(names, b) {
					t.Errorf("required built-in %s is missing", b)
				}
			}

			// Slots: exactly those the handlers read, the same in every locale.
			for _, in := range lm.Intents {
				var got []string
				for _, s := range in.Slots {
					got = append(got, s.Name)
				}
				if !slices.Equal(got, slotsOfIntents[in.Name]) {
					t.Errorf("%s slots = %v, handlers read %v", in.Name, got, slotsOfIntents[in.Name])
				}
			}
			if reference == nil {
				reference = slots
			} else {
				for name, want := range reference {
					if !slices.Equal(slots[name], want) {
						t.Errorf("%s slots %v differ from the first locale's %v", name, slots[name], want)
					}
				}
			}

			checkSamples(t, lm.Intents)
			checkTypes(t, locale, lm.Intents, lm.Types)
		})
	}
}

var (
	slotRef     = regexp.MustCompile(`\{([A-Za-z]+)\}`)
	sampleChars = regexp.MustCompile(`^[\p{L} '.]+$`)
)

func checkSamples(t *testing.T, intents []intentDef) {
	t.Helper()
	seen := map[string]string{}
	for _, in := range intents {
		builtIn := strings.HasPrefix(in.Name, "AMAZON.")
		if !builtIn && len(in.Samples) < 5 {
			t.Errorf("%s has %d sample utterances, want at least 5", in.Name, len(in.Samples))
		}
		used := map[string]bool{}
		for _, s := range in.Samples {
			key := strings.ToLower(s)
			if other, dup := seen[key]; dup {
				t.Errorf("sample %q of %s repeats %s", s, in.Name, other)
			}
			seen[key] = in.Name
			for _, m := range slotRef.FindAllStringSubmatch(s, -1) {
				used[m[1]] = true
				if !slices.ContainsFunc(in.Slots, func(d slotDef) bool { return d.Name == m[1] }) {
					t.Errorf("sample %q uses the undeclared slot %s", s, m[1])
				}
			}
			if !sampleChars.MatchString(slotRef.ReplaceAllString(s, "")) {
				t.Errorf("sample %q has characters Alexa does not accept", s)
			}
			if strings.TrimSpace(slotRef.ReplaceAllString(s, "")) == "" {
				t.Errorf("sample %q has no carrier phrase", s)
			}
		}
		for _, d := range in.Slots {
			if !used[d.Name] {
				t.Errorf("slot %s of %s is used in no sample", d.Name, in.Name)
			}
		}
	}
}

func checkTypes(t *testing.T, locale string, intents []intentDef, types []struct {
	Name   string      `json:"name"`
	Values []typeValue `json:"values"`
}) {
	t.Helper()
	custom := map[string][]typeValue{}
	for _, ty := range types {
		custom[ty.Name] = ty.Values
	}
	for _, in := range intents {
		for _, s := range in.Slots {
			if _, isCustom := custom[s.Type]; !strings.HasPrefix(s.Type, "AMAZON.") && !isCustom {
				t.Errorf("slot %s of %s has the unknown type %s", s.Name, in.Name, s.Type)
			}
		}
	}

	// The TimePeriod ids are the ones the Go code maps, and each phrase of the model resolves
	// to its id by keyword too (the fallback when the assistant resolves nothing).
	values := custom["TimePeriod"]
	var ids []string
	for _, v := range values {
		ids = append(ids, v.ID)
	}
	if !slices.Equal(ids, texts.PeriodIDs) {
		t.Fatalf("TimePeriod ids = %v, want %v", ids, texts.PeriodIDs)
	}
	tx := texts.For(locale)
	for _, v := range values {
		if tx.PeriodLabel(v.ID) != v.Name.Value {
			t.Errorf("%s: model value %q differs from the spoken label %q", v.ID, v.Name.Value, tx.PeriodLabel(v.ID))
		}
		for _, phrase := range append([]string{v.Name.Value}, v.Name.Synonyms...) {
			got := tx.PeriodID(phrase)
			if got == "" {
				got = texts.PeriodToday
			}
			if got != v.ID {
				t.Errorf("phrase %q resolves to %s by keyword, the model says %s", phrase, got, v.ID)
			}
		}
	}
}

func TestSkillManifest(t *testing.T) {
	var m struct {
		Manifest struct {
			PublishingInformation struct {
				Locales map[string]struct {
					Name           string   `json:"name"`
					Summary        string   `json:"summary"`
					Description    string   `json:"description"`
					ExamplePhrases []string `json:"examplePhrases"`
					SmallIconURI   string   `json:"smallIconUri"`
					LargeIconURI   string   `json:"largeIconUri"`
				} `json:"locales"`
			} `json:"publishingInformation"`
			PrivacyAndCompliance struct {
				Locales map[string]struct {
					PrivacyPolicyURL string `json:"privacyPolicyUrl"`
					TermsOfUseURL    string `json:"termsOfUseUrl"`
				} `json:"locales"`
			} `json:"privacyAndCompliance"`
			APIs struct {
				Custom struct {
					Endpoint struct {
						URI string `json:"uri"`
					} `json:"endpoint"`
				} `json:"custom"`
			} `json:"apis"`
		} `json:"manifest"`
	}
	readJSON(t, filepath.Join("skill-package", "skill.json"), &m)

	locales := m.Manifest.PublishingInformation.Locales
	for _, l := range modelLocales {
		info, ok := locales[l]
		if !ok {
			t.Errorf("no publishing information for %s", l)
			continue
		}
		if info.Name != "StudyAtrium" || info.Summary == "" || info.Description == "" || len(info.ExamplePhrases) == 0 {
			t.Errorf("%s: incomplete publishing information %+v", l, info)
		}
		checkExamplePhrases(t, l, info.ExamplePhrases)
		// The console requires both icons: PNG, 108x108 and 512x512.
		checkIcon(t, l, info.SmallIconURI, 108)
		checkIcon(t, l, info.LargeIconURI, 512)
		pc := m.Manifest.PrivacyAndCompliance.Locales[l]
		if !strings.HasPrefix(pc.PrivacyPolicyURL, "https://") {
			t.Errorf("%s: privacy policy URL %q is not https", l, pc.PrivacyPolicyURL)
		}
		// The terms of use live next to the privacy policy, in the locale's language.
		if want := pc.PrivacyPolicyURL + "terms/"; pc.TermsOfUseURL != want {
			t.Errorf("%s: terms of use URL %q, want %q", l, pc.TermsOfUseURL, want)
		}
	}
	if len(locales) != len(modelLocales) {
		t.Errorf("manifest locales %d, models %d", len(locales), len(modelLocales))
	}
	if got := m.Manifest.APIs.Custom.Endpoint.URI; got != "arn:aws:lambda:eu-west-1:ACCOUNT_ID:function:voice-bridge-studyatrium-skill" {
		t.Errorf("endpoint = %q", got)
	}

	raw, err := os.ReadFile(filepath.Join("skill-package", "skill.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, forbidden := range []string{"secret", "password", "token", "StudyLife"} {
		if strings.Contains(strings.ToLower(string(raw)), strings.ToLower(forbidden)) {
			t.Errorf("skill.json mentions %q", forbidden)
		}
	}
}

// launchWords are the words an example phrase may use to hand a request to the skill, by language;
// the first one opens the skill without a request.
var launchWords = map[string][]string{
	"de": {"öffne", "frag", "sag"},
	"en": {"open", "ask", "tell"},
}

// checkExamplePhrases enforces the certification rule that every example phrase is something the
// skill understands word for word: the first opens the skill by its invocation name, every other
// one is "Alexa, <ask|tell> <invocation name> [to] <utterance>" where the utterance is a sample of
// the locale's model, with any text in place of a slot.
func checkExamplePhrases(t *testing.T, locale string, phrases []string) {
	t.Helper()
	lm := loadModel(t, locale).InteractionModel.LanguageModel
	words := launchWords[locale[:2]]
	open := "alexa, " + words[0] + " " + lm.InvocationName
	for i, phrase := range phrases {
		p := strings.ToLower(phrase)
		if i == 0 {
			if p != open {
				t.Errorf("%s: first example phrase %q, want %q", locale, phrase, open)
			}
			continue
		}
		var utterance string
		for _, w := range words[1:] {
			if rest, ok := strings.CutPrefix(p, "alexa, "+w+" "+lm.InvocationName+" "); ok {
				utterance = strings.TrimPrefix(rest, "to ")
			}
		}
		if utterance == "" {
			t.Errorf("%s: example phrase %q does not hand a request to %q", locale, phrase, lm.InvocationName)
			continue
		}
		if !matchesSample(lm.Intents, utterance) {
			t.Errorf("%s: example phrase %q matches no sample utterance", locale, phrase)
		}
	}
}

func matchesSample(intents []intentDef, utterance string) bool {
	for _, in := range intents {
		for _, s := range in.Samples {
			// QuoteMeta escapes the braces of a slot reference; undo that, then let a slot take any text.
			quoted := strings.NewReplacer(`\{`, "{", `\}`, "}").Replace(regexp.QuoteMeta(strings.ToLower(s)))
			pattern := slotRef.ReplaceAllString(quoted, `.+`)
			if regexp.MustCompile("^" + pattern + "$").MatchString(utterance) {
				return true
			}
		}
	}
	return false
}

// checkIcon asserts that uri names a file in the skill package (file://, as the ASK CLI reads it)
// that is a PNG of size x size pixels.
func checkIcon(t *testing.T, locale, uri string, size int) {
	t.Helper()
	rel, ok := strings.CutPrefix(uri, "file://")
	if !ok {
		t.Errorf("%s: icon %q is not a file:// URI in the skill package", locale, uri)
		return
	}
	f, err := os.Open(filepath.Join("skill-package", filepath.FromSlash(rel)))
	if err != nil {
		t.Errorf("%s: icon %q: %v", locale, uri, err)
		return
	}
	defer func() { _ = f.Close() }()
	cfg, format, err := image.DecodeConfig(f)
	if err != nil || format != "png" {
		t.Errorf("%s: icon %q is not a PNG (%v)", locale, uri, err)
		return
	}
	if cfg.Width != size || cfg.Height != size {
		t.Errorf("%s: icon %q is %dx%d, want %dx%d", locale, uri, cfg.Width, cfg.Height, size, size)
	}
}

// TestSkillImportsOnlyWhatItMayImport mirrors rule 4 of ADR 0001: a skill imports the standard
// library, internal/ports and its own subpackages, nothing else.
func TestSkillImportsOnlyWhatItMayImport(t *testing.T) {
	const (
		module = "github.com/lukislp/voice-bridge/"
		ports  = module + "internal/ports"
		own    = module + "skills/studyatrium"
	)
	for _, dir := range []string{".", "texts"} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, file := range files {
			if strings.HasSuffix(file, "_test.go") {
				continue
			}
			f, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
			if err != nil {
				t.Fatal(err)
			}
			for _, imp := range f.Imports {
				path, _ := strconv.Unquote(imp.Path.Value)
				std := !strings.Contains(strings.Split(path, "/")[0], ".")
				switch {
				case std && path != "net/http" && !strings.HasPrefix(path, "net/http/"):
				case path == ports, path == own, strings.HasPrefix(path, own+"/"):
				default:
					t.Errorf("%s imports %s", file, path)
				}
			}
		}
	}
}
