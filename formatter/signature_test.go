package formatter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormat_MethodSignatures(t *testing.T) {
	const service = "service Example\n  "
	for _, tc := range []struct {
		name, input, want string
	}{
		{"proxy", "-  proxy\tContactsService.GetContact", "- proxy ContactsService.GetContact"},
		{"unqualified proxy", "- proxy Tunnel", "- proxy Tunnel"},
		{"empty", "- Ping ( )", "- Ping()"},
		{"explicit empty output", "- Ping() => ( )", "- Ping() => ()"},
		{"input stream", "- stream\tReceive(message:string)", "- stream Receive(message: string)"},
		{"output stream", "- Send()=>stream (message:string)", "- Send() => stream (message: string)"},
		{
			"both streams and nested maps",
			"- stream Exchange (batch?: []map < string, map<string, []Message> >|first:uint64) => stream (done:bool | result?:Message)",
			"- stream Exchange(batch?: []map<string,map<string,[]Message>>, first: uint64) => stream (done: bool, result?: Message)",
		},
		{"succinct", "- Download ( Request )  =>  (file)", "- Download(Request) => (file)"},
		{
			"mixed separators on both sides",
			"- Search(word:string limit?:uint32,sort:string |reverse:bool) => (total:uint32 results:[]Result | next?:string,)",
			"- Search(word: string, limit?: uint32, sort: string, reverse: bool) => (total: uint32, results: []Result, next?: string)",
		},
		{
			"pipes inside words",
			"- Read|Write(key|name:Key|Name | value:Value| rev:int) => (data:map<Key|Name,Value|Other>)",
			"- Read|Write(key|name: Key|Name, value: Value|, rev: int) => (data: map<Key|Name,Value|Other>)",
		},
		{"spaced name compatibility", "-   stream  Se nd (req:string)", "- stream Send(req: string)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, err := Format(strings.NewReader(service+tc.input+"\n"), false)
			require.NoError(t, err)
			assert.Equal(t, service+tc.want+"\n", out)
			again, err := Format(strings.NewReader(out), false)
			require.NoError(t, err)
			assert.Equal(t, out, again)
		})
	}
}

func TestFormat_MalformedMethodSignatures(t *testing.T) {
	for _, signature := range []string{
		"- ()",
		"- Ping",
		"- Ping)(",
		"- Ping(a: string",
		"- Ping(a:)",
		"- Ping(a:b:c)",
		"- Ping(a:map<string,map<string,int>)",
		"- Ping(a:map<string,>)",
		"- Ping(a:[string])",
		"- Ping(a:Named|b:int)", // The embedded bar does not start a separator token.
		"- Ping(Request, Other)",
		"- Ping() =>",
		"- Ping() => streaming()",
		"- Ping() => () => ()",
		"- proxy",
		"- proxy ContactsService.GetContact()",
	} {
		t.Run(signature, func(t *testing.T) {
			out, err := Format(strings.NewReader("service Example\n  "+signature+"\n"), false)
			require.ErrorContains(t, err, "process lines: format:")
			assert.Empty(t, out)
		})
	}
}
