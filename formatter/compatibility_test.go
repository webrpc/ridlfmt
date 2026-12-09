package formatter

import (
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFormatRIDLCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, input, want string
	}{
		{
			name:  "header literal preserves spaces and delimiter",
			input: `name   =   "Ops  =  Admin" # team` + "\n",
			want:  `name = "Ops  =  Admin" # team` + "\n",
		},
		{
			name: "quoted imports in both layouts",
			input: `import    "extra  types.ridl"
import
 -  "other:  types.ridl" # import comment
`,
			want: `import "extra  types.ridl"
import
  - "other:  types.ridl" # import comment
`,
		},
		{
			name: "enum values preserve spaces and hyphens",
			input: `enum Region : string
 - US="us-east"
 - METRO = "New  York"
enum Number: int32
 - NEG = "-1"
`,
			want: `enum Region: string
  - US = "us-east"
  - METRO = "New  York"
enum Number: int32
  - NEG = "-1"
`,
		},
		{
			name: "bare error and escaped quoted error",
			input: `error 1000 Missing missing HTTP 404
error 1001 Invalid "say \" hello # there \"" # default status
`,
			want: `error 1000 Missing missing                   HTTP 404
error 1001 Invalid "say \" hello # there \"" # default status
`,
		},
		{
			name: "same-line tags and bare metadata hashes",
			input: `type ID: string    + custom="two  words"
enum Region: string
 - US="us-east" + custom = "a:b"
struct Req
 - ID: ID  + custom.note="a:b" # field docs
   + other = x:#frag # tag comment
 - Name: string
   + custom.note="a=b" # no duplicate
`,
			want: `type ID: string + custom = "two  words"
enum Region: string
  - US = "us-east" + custom = "a:b"
struct Req
  - ID: ID + custom.note = "a:b" # field docs
    + other = x:#frag # tag comment
  - Name: string
    + custom.note = "a=b" # no duplicate
`,
		},
		{
			name: "same-line options keep comments and use predefined verb order",
			input: `service Example
 - Search(q:string)+ QUERY /search # method docs
   + GET /search
 - Ping() + @note = "literal ) + #" # annotation comment
 - Routed() + success 201
   + POST /routed
 - Fails() + error NotFound
`,
			want: `service Example
  - Search(q: string) # method docs
    + GET    /search
    + QUERY  /search
  - Ping()
    + @note = "literal ) + #" # annotation comment
  - Routed()
    + POST   /routed
    + success 201
  - Fails()
    + error   NotFound
`,
		},
		{
			name: "legacy colon annotations preserve old whitespace semantics",
			input: `service Example
 - Ping()
   + @note:two   words
   + @label:"two   words"
`,
			want: `service Example
  - Ping()
    + @note = "two words"
    + @label = "two   words"
`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := Format(strings.NewReader(tc.input), false)
			require.NoError(t, err)
			assert.Equal(t, tc.want, got)
			again, err := Format(strings.NewReader(got), false)
			require.NoError(t, err)
			assert.Equal(t, got, again)
		})
	}
}
