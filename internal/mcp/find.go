// Copyright 2021 FerretDB Inc.
//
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

package mcp

import (
	"context"
	"log/slog"

	"github.com/FerretDB/wire/wirebson"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// findArgs represents the arguments for the find tool.
type findArgs struct {
	Collection string `json:"collection"`
	Database   string `json:"database"`
	Limit      int64  `json:"limit"`
}

// find returns documents from the collection.
func (s *server) find(ctx context.Context, _ *mcp.CallToolRequest, args findArgs) (*mcp.CallToolResult, any, error) { //nolint:lll // for readability
	if s.l.Enabled(ctx, slog.LevelDebug) {
		s.l.DebugContext(ctx, "find", slog.Any("params", args))
	}

	req := wirebson.MustDocument(
		"find", args.Collection,
		"limit", args.Limit,
		"$db", args.Database,
	)

	result, err := s.handle(ctx, req)

	return result, nil, err
}
