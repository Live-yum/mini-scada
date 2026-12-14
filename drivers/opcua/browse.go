package opcua

import (
	"context"
	"errors"
	"strings"
	"time"

	client "github.com/gopcua/opcua"
	"github.com/gopcua/opcua/id"
	"github.com/gopcua/opcua/ua"
)

// BrowseNode is one browsable child, with the namespace URI resolved from the
// current server index so stored configuration survives namespace remapping.
type BrowseNode struct {
	NodeID       string `json:"nodeId"`
	BrowseName   string `json:"browseName"`
	DisplayName  string `json:"displayName"`
	NodeClass    string `json:"nodeClass"`
	NamespaceURI string `json:"namespaceUri,omitempty"`
	TypeDef      string `json:"typeDefinition,omitempty"`
}

// Browse walks the hierarchical references under root (ObjectsFolder when
// empty). depth is 1..5 and limit is the total node budget (1..500). Only read
// services are called. A failed child is skipped; a failed root is returned.
func Browse(ctx context.Context, o Options, root string, depth, limit int) ([]BrowseNode, bool, error) {
	return BrowseWithCredentials(ctx, o, nil, root, depth, limit)
}

// BrowseWithCredentials browses with the configured session authentication.
func BrowseWithCredentials(ctx context.Context, o Options, credentials *Credentials, root string, depth, limit int) ([]BrowseNode, bool, error) {
	return walkNodes(ctx, o, credentials, root, depth, limit, false)
}

// BrowseVariables traverses object folders in one session, independent of the
// interactive browser's depth/page. Never silently claim a partial tree is complete.
func BrowseVariables(ctx context.Context, o Options, credentials *Credentials, root string) ([]BrowseNode, bool, error) {
	return walkNodes(ctx, o, credentials, root, 0, 10000, true)
}

func walkNodes(ctx context.Context, o Options, credentials *Credentials, root string, depth, limit int, all bool) ([]BrowseNode, bool, error) {
	if e := ValidateOptions(o); e != nil {
		return nil, false, e
	}
	if e := validCredentials(o, credentials); e != nil {
		return nil, false, e
	}
	if !all && (depth < 1 || depth > 5) {
		return nil, false, errors.New("browse depth must be 1..5")
	}
	if !all && (limit < 1 || limit > 500) {
		return nil, false, errors.New("browse limit must be 1..500")
	}
	start := ua.NewNumericNodeID(0, 85)
	if root != "" {
		validPrefix := false
		for _, prefix := range []string{"i=", "s=", "g=", "b=", "ns=", "nsu="} {
			if strings.HasPrefix(root, prefix) {
				validPrefix = true
				break
			}
		}
		parsed, e := ua.ParseNodeID(root)
		if !validPrefix || e != nil {
			return nil, false, errors.New("invalid root node id")
		}
		start = parsed
	}
	timeout := time.Duration(o.TimeoutMS) * time.Millisecond
	if all && timeout < 60*time.Second {
		timeout = 60 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	c, e := newClient(o, credentials)
	if e != nil {
		return nil, false, e
	}
	if e = c.Connect(ctx); e != nil {
		return nil, false, e
	}
	defer func() {
		closeCtx, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Close(closeCtx)
	}()
	namespaceURIs, e := serverNamespaces(ctx, c)
	if e != nil {
		return nil, false, e
	}
	type pending struct {
		id    *ua.NodeID
		depth int
	}
	queue := []pending{{id: start, depth: 0}}
	visited := map[string]bool{start.String(): true}
	nodes := make([]BrowseNode, 0, limit)
	truncated, incomplete := false, false
	for len(queue) > 0 {
		if e := ctx.Err(); e != nil {
			return nil, false, e
		}
		current := queue[0]
		queue = queue[1:]
		refs, e := c.Node(current.id).References(ctx, id.HierarchicalReferences, ua.BrowseDirectionForward, ua.NodeClassUnspecified, true)
		if e != nil {
			if current.depth == 0 || ctx.Err() != nil {
				return nil, false, e
			}
			if all {
				incomplete = true
			}
			continue
		}
		for _, ref := range refs {
			if ref == nil || ref.NodeID == nil || ref.NodeID.NodeID == nil {
				continue
			}
			key := ref.NodeID.NodeID.String()
			if visited[key] {
				continue
			}
			visited[key] = true
			if len(nodes) >= limit || (all && len(visited) > 50001) {
				truncated = true
				break
			}
			node := BrowseNode{
				NodeID:      key,
				NodeClass:   ref.NodeClass.String(),
				DisplayName: ref.DisplayName.Text,
			}
			if ref.BrowseName != nil {
				node.BrowseName = ref.BrowseName.Name
			}
			if ns := int(ref.NodeID.NodeID.Namespace()); ns >= 0 && ns < len(namespaceURIs) {
				node.NamespaceURI = namespaceURIs[ns]
			}
			if ref.TypeDefinition != nil && ref.TypeDefinition.NodeID != nil {
				node.TypeDef = ref.TypeDefinition.NodeID.String()
			}
			if !all || ref.NodeClass == ua.NodeClassVariable {
				nodes = append(nodes, node)
			}
			// Only objects are traversed: variables are leaves that may still
			// hold children in some servers, but following them explodes the
			// budget without helping point selection.
			if ref.NodeClass == ua.NodeClassObject && (all || current.depth+1 < depth) {
				queue = append(queue, pending{id: ref.NodeID.NodeID, depth: current.depth + 1})
			}
		}
		if truncated {
			break
		}
	}
	return nodes, truncated || incomplete, nil
}

// serverNamespaces reads the server namespace array once per session.
func serverNamespaces(ctx context.Context, c *client.Client) ([]string, error) {
	dv, e := readValue(ctx, c, ua.NewNumericNodeID(0, 2255))
	if e != nil {
		return nil, e
	}
	list, ok := dv.Value.Value().([]string)
	if !ok {
		return nil, errors.New("invalid namespace array")
	}
	return list, nil
}
