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

// Package securetransport validates transport security configuration.
package securetransport

import (
	"fmt"
	"net/url"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ValidatePostgreSQLTLS rejects non-verifying and non-TLS PostgreSQL connection paths.
func ValidatePostgreSQLTLS(dsn string) error {
	u, err := url.Parse(dsn)
	if err != nil || u.Query().Get("sslmode") != "verify-full" {
		return fmt.Errorf("the PostgreSQL URL must specify sslmode=verify-full")
	}

	config, err := pgxpool.ParseConfig(u.String())
	if err != nil {
		return fmt.Errorf("the PostgreSQL URL or its TLS settings are invalid")
	}

	verified := config.ConnConfig.TLSConfig
	if verified == nil || verified.InsecureSkipVerify || verified.ServerName == "" {
		return fmt.Errorf("the PostgreSQL connection must verify the server identity")
	}

	for _, fallback := range config.ConnConfig.Fallbacks {
		verified = fallback.TLSConfig
		if verified == nil || verified.InsecureSkipVerify || verified.ServerName == "" {
			return fmt.Errorf("every PostgreSQL fallback must verify the server identity")
		}
	}

	return nil
}
