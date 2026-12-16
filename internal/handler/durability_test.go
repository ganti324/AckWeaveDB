// Copyright 2026 ParrotDB contributors.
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

package handler

import (
	"testing"

	"github.com/FerretDB/wire/wirebson"
	"github.com/stretchr/testify/require"

	"github.com/FerretDB/FerretDB/v2/internal/documentdb"
)

func TestParseWriteConcern(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		doc       *wirebson.Document
		want      documentdb.Durability
		wantSet   bool
		wantError bool
	}{
		{
			name: "omitted",
			doc:  wirebson.MustDocument(),
		},
		{
			name: "empty",
			doc:  wirebson.MustDocument("writeConcern", wirebson.MustDocument()),
		},
		{
			name:    "w one",
			doc:     wirebson.MustDocument("writeConcern", wirebson.MustDocument("w", int32(1))),
			want:    documentdb.DurabilityLocal,
			wantSet: true,
		},
		{
			name:    "w majority",
			doc:     wirebson.MustDocument("writeConcern", wirebson.MustDocument("w", "majority")),
			want:    documentdb.DurabilityQuorum,
			wantSet: true,
		},
		{
			name:      "unacknowledged writes are unsupported",
			doc:       wirebson.MustDocument("writeConcern", wirebson.MustDocument("w", int32(0))),
			wantError: true,
		},
		{
			name:      "unsupported timeout",
			doc:       wirebson.MustDocument("writeConcern", wirebson.MustDocument("w", "majority", "wtimeoutMS", int32(100))),
			wantError: true,
		},
		{
			name:      "wrong document type",
			doc:       wirebson.MustDocument("writeConcern", "majority"),
			wantError: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := parseWriteConcern(tt.doc)
			if tt.wantError {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			if tt.wantSet {
				require.NotNil(t, got)
				require.Equal(t, tt.want, *got)
				return
			}
			require.Nil(t, got)
		})
	}
}
