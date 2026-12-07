// Package access defines demo personas and the single ACL gate Allowed().
package access

// Group is a document ACL label.
type Group string

const (
	Public      Group = "public"
	Engineering Group = "engineering"
	Finance     Group = "finance"
	HR          Group = "hr"
	Legal       Group = "legal"
	Executive   Group = "executive"
)

// AllGroups is the fixed demo set (also LanceDB boolean columns).
var AllGroups = []Group{Public, Engineering, Finance, HR, Legal, Executive}

type User struct {
	ID     string
	Name   string
	Groups []Group
}

var Personas = map[string]User{
	"guest":     {ID: "guest", Name: "Guest", Groups: []Group{Public}},
	"engineer":  {ID: "engineer", Name: "Engineer", Groups: []Group{Public, Engineering}},
	"finance":   {ID: "finance", Name: "Finance", Groups: []Group{Public, Finance}},
	"hr":        {ID: "hr", Name: "HR", Groups: []Group{Public, HR}},
	"legal":     {ID: "legal", Name: "Legal", Groups: []Group{Public, Legal}},
	"executive": {ID: "executive", Name: "Executive", Groups: []Group{Public, Engineering, Finance, HR, Legal, Executive}},
}

// ChunkACL is the set of groups allowed to read a chunk.
type ChunkACL map[Group]bool

// Allowed reports whether user may read chunk. All ACL logic lives here.
func Allowed(user User, acl ChunkACL) bool {
	for _, g := range user.Groups {
		if acl[g] {
			return true
		}
	}
	return false
}

// FilterSQL builds a LanceDB pre-filter for the user's groups.
func FilterSQL(user User) string {
	if len(user.Groups) == 0 {
		return "g_public = true AND g_public = false" // match nothing
	}
	parts := make([]string, 0, len(user.Groups))
	for _, g := range user.Groups {
		parts = append(parts, "g_"+string(g)+" = true")
	}
	out := parts[0]
	for i := 1; i < len(parts); i++ {
		out += " OR " + parts[i]
	}
	return "(" + out + ")"
}
