package history

import "github.com/neilpeterson/termetry/internal/config"

// stubCatalog stands in for internal/catalog, which history may not import
// (internal/connect's TestImportGraph): it knows the pane and connection
// types these tests use and accepts their options, settings and queries.
type stubCatalog struct{}

func (stubCatalog) PaneTypes() []string                                { return []string{"line", "table"} }
func (stubCatalog) ConnectionTypes() []string                          { return []string{"azure"} }
func (stubCatalog) CheckPane(config.Pane) error                        { return nil }
func (stubCatalog) CheckConnection(config.Connection) error            { return nil }
func (stubCatalog) CheckQuery(config.Connection, config.Query) error   { return nil }
func (stubCatalog) MinHeight(string) int                               { return 0 }
func (stubCatalog) ValueFormat(config.Connection, config.Query) string { return "" }
