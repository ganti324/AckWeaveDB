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
	"fmt"

	"github.com/AlekSi/lazyerrors"
	"github.com/FerretDB/wire/wirebson"

	"github.com/FerretDB/FerretDB/v2/internal/documentdb"
	"github.com/FerretDB/FerretDB/v2/internal/mongoerrors"
)

func parseDurability(doc wirebson.AnyDocument) (documentdb.Durability, error) {
	valueAny, err := getOptionalParamAny(doc, "durability", nil)
	if err != nil {
		return "", lazyerrors.Error(err)
	}
	if valueAny == nil {
		return "", nil
	}

	value, err := getRequiredParam[string](doc, "durability")
	if err != nil {
		return "", lazyerrors.Error(err)
	}

	switch value {
	case string(documentdb.DurabilityLocal):
		return documentdb.DurabilityLocal, nil
	case string(documentdb.DurabilityQuorum):
		return documentdb.DurabilityQuorum, nil
	default:
		msg := fmt.Sprintf("Unsupported durability policy %q; expected \"local\" or \"quorum\"", value)
		return "", lazyerrors.Error(mongoerrors.NewWithArgument(mongoerrors.ErrBadValue, msg, "durability"))
	}
}
