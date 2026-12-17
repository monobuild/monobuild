// Copyright © 2026 Sascha Andres <monobuild@sascha.livingit.de>
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//     http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package daemon

import (
	"fmt"
	"net/url"
)

// Sizes of the graph in pixels
const (
	nodeWidth    = 190
	nodeHeight   = 56
	columnGap    = 72
	rowGap       = 16
	graphPadding = 16
	columnHeader = 28
	labelLength  = 22
)

// graphView is the layout of the build graph: one column per stage, edges from a dependency to its user
type graphView struct {
	Width, Height int
	NodeWidth     int
	NodeHeight    int
	Columns       []graphColumn
	Nodes         []graphNode
	Edges         []string // Edges are SVG path data
}

type graphColumn struct {
	X     int
	Label string
}

type graphNode struct {
	X, Y     int
	TextX    int    // TextX is the left edge of the texts
	LabelY   int    // LabelY is the baseline of the label
	StatusY  int    // StatusY is the baseline of the status
	Label    string // Label is shortened to fit the node
	Full     string // Full is the complete label
	Status   ConfigurationStatus
	Error    string
	Worker   string // Worker is the address of the worker of the configuration, on a coordinator
	Href     string
	Selected bool
}

// layoutGraph places the configurations of the build in columns and connects dependencies
func layoutGraph(info Build, selected string) graphView {
	view := graphView{NodeWidth: nodeWidth, NodeHeight: nodeHeight}
	position := make(map[string][2]int)
	rows := 0
	for column, stage := range info.Stages {
		x := graphPadding + column*(nodeWidth+columnGap)
		view.Columns = append(view.Columns, graphColumn{X: x, Label: stage.Label})
		for row, c := range stage.Configurations {
			y := graphPadding + columnHeader + row*(nodeHeight+rowGap)
			position[c.Label] = [2]int{x, y}
			view.Nodes = append(view.Nodes, graphNode{
				X: x, Y: y, TextX: x + 12, LabelY: y + 23, StatusY: y + 42, Label: shorten(c.Label), Full: c.Label, Status: c.Status, Error: c.Error, Worker: c.Worker,
				Href:     "/builds/" + info.ID + "?configuration=" + url.QueryEscape(c.Label) + "#output",
				Selected: c.Label == selected,
			})
		}
		rows = max(rows, len(stage.Configurations))
	}
	for _, stage := range info.Stages {
		for _, c := range stage.Configurations {
			to := position[c.Label]
			for _, dependency := range c.Dependencies {
				from, ok := position[dependency]
				if !ok {
					continue
				}
				x1, y1, x2, y2 := from[0]+nodeWidth, from[1]+nodeHeight/2, to[0], to[1]+nodeHeight/2
				middle := (x1 + x2) / 2
				view.Edges = append(view.Edges, fmt.Sprintf("M%d %d C%d %d, %d %d, %d %d", x1, y1, middle, y1, middle, y2, x2, y2))
			}
		}
	}
	view.Width = 2*graphPadding + max(len(info.Stages), 1)*(nodeWidth+columnGap) - columnGap
	view.Height = 2*graphPadding + columnHeader + max(rows, 1)*(nodeHeight+rowGap) - rowGap
	return view
}

// shorten cuts a label that does not fit into a node
func shorten(label string) string {
	runes := []rune(label)
	if len(runes) <= labelLength {
		return label
	}
	return string(runes[:labelLength-1]) + "…"
}
