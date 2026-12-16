package sqlserver

import (
	"errors"

	"github.com/neilpeterson/termetry/internal/connect"
	"github.com/neilpeterson/termetry/internal/data"
	"github.com/neilpeterson/termetry/internal/frame"
)

var _ connect.Demoer = (*Connector)(nil)

// Demo refuses: there is no SQL demo data yet (#98), so a sql query on the
// demo connection shows this in its pane.
func (*Connector) Demo(connect.Query, data.Window, connect.DemoState) ([]frame.Frame, error) {
	return nil, errors.New("the demo doesn't run SQL queries")
}

// DemoDescribe captions the query with its kind.
func (*Connector) DemoDescribe(connect.Query) connect.Description {
	return connect.Description{Caption: Kind}
}
