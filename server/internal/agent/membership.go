package agent

// Memberships.
//
// One machine can be a member of several Lanhive clusters at once. That is what
// makes the product work when every computer on the LAN runs the desktop app:
// each one is a coordinator, and each one's dashboard should be able to pull
// the others into its own pool. An agent that joined only its first cluster
// would ignore every later invitation, so the second computer would never
// appear in the first one's pool.
//
// Each membership is just a coordinator URL, a token and the node id that
// coordinator assigned. Heartbeats go out to every membership on the agent's
// normal interval; a cluster that stops answering is retried, not dropped, so
// it recovers on its own when the coordinator comes back.

import (
	"fmt"
	"os"
	"sync"

	"github.com/seramys/lanhive/server/internal/model"
)

type membership struct {
	url    string
	token  string
	id     string
	secret string
}

type memberships struct {
	mu    sync.Mutex
	byURL map[string]*membership
}

func newMemberships() *memberships {
	return &memberships{byURL: map[string]*membership{}}
}

// add registers a coordinator to join. A duplicate invitation is ignored.
func (m *memberships) add(url, token string) {
	if url == "" {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, ok := m.byURL[url]; ok {
		return
	}
	m.byURL[url] = &membership{url: url, token: token}
	fmt.Printf("加入集群 %s\n", url)
}

// anyJoined reports whether at least one coordinator has assigned an id, which
// is what the beacon's "joined" flag means to a dashboard.
func (m *memberships) anyJoined() bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, mb := range m.byURL {
		if mb.id != "" {
			return true
		}
	}
	return false
}

// beatAll sends one heartbeat to every membership, registering first when the
// cluster has not assigned an id yet. handle runs any commands it returns.
func (a *Agent) beatAll(n model.Node, handle func(model.Command)) {
	reg := a.reg
	reg.mu.Lock()
	list := make([]membership, 0, len(reg.byURL))
	for _, mb := range reg.byURL {
		list = append(list, *mb)
	}
	reg.mu.Unlock()

	for _, mb := range list {
		reg.mu.Lock()
		cur := reg.byURL[mb.url]
		id, secret := cur.id, cur.secret
		reg.mu.Unlock()

		body := n
		body.ID = id

		if id == "" {
			var resp struct {
				ID     string `json:"id"`
				Secret string `json:"secret"`
			}
			if err := a.postTo(mb.url, mb.token, secret, "/api/nodes/register", body, &resp); err != nil {
				fmt.Fprintf(os.Stderr, "接入 %s 失败: %v\n", mb.url, err)
				continue
			}
			reg.mu.Lock()
			if c, ok := reg.byURL[mb.url]; ok {
				c.id = resp.ID
				c.secret = resp.Secret
			}
			reg.mu.Unlock()
			fmt.Printf("已接入 %s as %s (%s)\n", mb.url, resp.ID, n.Name)
			continue
		}

		var hb struct {
			Commands []model.Command `json:"commands"`
		}
		if err := a.postTo(mb.url, mb.token, secret, "/api/nodes/heartbeat", body, &hb); err != nil {
			// The coordinator may have restarted and lost the node; clear the
			// id so the next beat re-registers instead of failing forever.
			reg.mu.Lock()
			if cur, ok := reg.byURL[mb.url]; ok {
				cur.id = ""
				cur.secret = ""
			}
			reg.mu.Unlock()
			continue
		}
		for _, cmd := range hb.Commands {
			handle(cmd)
		}
	}
}
