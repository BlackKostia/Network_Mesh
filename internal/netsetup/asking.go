package netsetup

import (
	"encoding/json"
	"io"

	"golang.org/x/net/dns/dnsmessage"
)

// In Windows one service of the system asks for the names of sites, for all
// programs alike. So while a program has a way of its own, our service has those
// questions sent to itself, finds out which program each of them comes from, and
// passes it to the app, which asks where the rule for that program says.

// askMark starts a question to the app, its answer, and news about them.
const askMark = 3

// Asking is a question about a name.
type Asking struct {
	ID    uint32 `json:"id"`
	Query []byte `json:"query"` // the message of DNS
	TCP   bool   `json:"tcp,omitempty"`
	// Who are the files of the programs that have asked for the name just now, the
	// last one at the end. An empty one is a program that has ended since.
	Who []string `json:"who,omitempty"`
}

// Why questions of programs do not come to the app.
const (
	NamesOn        = "on"        // they do
	NamesEncrypted = "encrypted" // Windows itself asks in a way that nobody can read
	NamesPolicy    = "policy"    // an organization has rules for names on this computer
	NamesOthers    = "others"    // another program answers for all names
)

type askingMessage struct {
	Asking
	Answer []byte `json:"answer,omitempty"`
	State  string `json:"state,omitempty"` // one of the above, or an error
}

// maxAsking is how many questions the app answers at the same time.
const maxAsking = 256

// Answering takes the questions out of what comes from the adapter. answer runs for
// several at once. state learns whether they come at all.
func Answering(c io.ReadWriteCloser, answer func(Asking) []byte, state func(string)) io.ReadWriteCloser {
	return &answering{ReadWriteCloser: c, answer: answer, state: state, busy: make(chan struct{}, maxAsking)}
}

type answering struct {
	io.ReadWriteCloser
	answer func(Asking) []byte
	state  func(string)
	busy   chan struct{}
}

func (a *answering) Read(b []byte) (int, error) {
	for {
		n, err := a.ReadWriteCloser.Read(b)
		if err != nil || n == 0 || b[0] != askMark {
			return n, err
		}
		var m askingMessage
		if json.Unmarshal(b[1:n], &m) != nil {
			continue
		}
		if m.State != "" {
			a.state(m.State)
			continue
		}
		select {
		case a.busy <- struct{}{}:
		default:
			continue // Windows asks again
		}
		go func() {
			defer func() { <-a.busy }()
			b := (askingMessage{Asking: Asking{ID: m.ID}, Answer: a.answer(m.Asking)}).pack()
			if b == nil { // too long, and silence would look like an app that hangs
				b = (askingMessage{Asking: Asking{ID: m.ID}, Answer: Refuse(m.Query)}).pack()
			}
			if b != nil {
				a.ReadWriteCloser.Write(b)
			}
		}()
	}
}

// Refuse answers that the name cannot be found out now. It is nil if that was no
// question.
func Refuse(query []byte) []byte {
	var p dnsmessage.Parser
	head, err := p.Start(query)
	if err != nil {
		return nil
	}
	q, err := p.Question()
	if err != nil {
		return nil
	}
	b, _ := (&dnsmessage.Message{
		Header:    dnsmessage.Header{ID: head.ID, Response: true, OpCode: head.OpCode, RecursionDesired: head.RecursionDesired, RecursionAvailable: true, RCode: dnsmessage.RCodeServerFailure},
		Questions: []dnsmessage.Question{q},
	}).Pack()
	return b
}

func (m askingMessage) pack() []byte {
	b, err := json.Marshal(m)
	if err != nil || len(b) > maxOrder {
		return nil
	}
	return append([]byte{askMark}, b...)
}
