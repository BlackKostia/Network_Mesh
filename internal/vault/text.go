package vault

import (
	"encoding/json"
	"errors"
)

// Text is a secret inside a JSON file. An older version has written it as a
// plain string.
type Text struct {
	value  string
	known  bool
	sealed string
	about  string // for which sealed was made in this run
	plain  bool   // it is in the file as it is
}

// NewText is a secret that is not saved yet.
func NewText(s string) Text { return Text{value: s, known: true} }

// OldText is a secret that an older version has saved in plain text.
func OldText(s string) Text { return Text{value: s, known: true, plain: true} }

type textJSON struct {
	Sealed string `json:"sealed,omitempty"`
	// Forgotten says that there was no way to save it.
	Forgotten bool `json:"forgotten,omitempty"`
}

func (t Text) MarshalJSON() ([]byte, error) {
	switch {
	case t.sealed != "":
		return json.Marshal(textJSON{Sealed: t.sealed})
	case t.plain:
		return json.Marshal(t.value)
	}
	return json.Marshal(textJSON{Forgotten: true})
}

func (t *Text) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*t = OldText(s)
		return nil
	}
	var x textJSON
	if err := json.Unmarshal(b, &x); err != nil {
		return err
	}
	*t = Text{sealed: x.Sealed}
	return nil
}

// IsZero is for the omitzero option of JSON.
func (t Text) IsZero() bool { return t == Text{} }

// Plain reports whether the file has it in plain text.
func (t Text) Plain() bool { return t.plain }

// Unsaved reports whether it is only in memory.
func (t Text) Unsaved() bool { return t.known && !t.plain && t.sealed == "" }

// Get returns the secret, or an error of this package.
func (t *Text) Get(v *Vault, about string) (string, error) {
	if t.known {
		return t.value, nil
	}
	if t.sealed == "" {
		return "", ErrForgotten
	}
	b, err := v.Unseal(about, t.sealed)
	if err != nil {
		return "", err
	}
	t.value, t.known, t.about = string(b), true, about
	return t.value, nil
}

// Pack seals the secret before its file is written, if that is possible now.
// If not, the file keeps what it has.
func (t *Text) Pack(v *Vault, about string) {
	if !t.known || t.sealed != "" && t.about == about && !t.plain {
		return
	}
	if t.plain && !v.MayMove() {
		return
	}
	s, err := v.Seal(about, []byte(t.value))
	if err != nil {
		if t.about != about { // it would not open there
			t.sealed = ""
		}
		return
	}
	if b, err := v.Unseal(about, s); err != nil || string(b) != t.value {
		return
	}
	t.sealed, t.about, t.plain = s, about, false
}

// Gone reports whether an error means that the user has to enter the secret
// again. Otherwise it may be there later.
func Gone(err error) bool {
	return errors.Is(err, ErrForgotten) || errors.Is(err, ErrLost) || errors.Is(err, ErrDamaged)
}
