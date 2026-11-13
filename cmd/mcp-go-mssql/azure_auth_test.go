package main

import (
	"strings"
	"testing"
)

func TestAzureAccessTokenForcesTLSInDeveloperMode(t *testing.T) {
	const token = "super-secret-token"
	getenv := func(k string) string {
		switch k {
		case "MSSQL_SERVER":
			return "sql.example"
		case "MSSQL_DATABASE":
			return "app"
		case "MSSQL_AUTH":
			return "azure-access-token"
		case "MSSQL_ACCESS_TOKEN":
			return token
		case "DEVELOPER_MODE":
			return "true"
		case "MSSQL_ENCRYPT":
			return "false"
		default:
			return ""
		}
	}
	conn, err := buildSecureConnectionStringFromEnvironment(getenv)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(conn, "encrypt=true") || !strings.Contains(conn, "trustservercertificate=false") {
		t.Fatalf("DSN = %s, want forced TLS", conn)
	}
	if strings.Contains(conn, "password=") || strings.Contains(conn, token) {
		t.Fatal("token or password leaked into the DSN")
	}
}

func TestAzureAccessTokenMissingToken(t *testing.T) {
	getenv := func(k string) string {
		switch k {
		case "MSSQL_SERVER":
			return "sql.example"
		case "MSSQL_DATABASE":
			return "app"
		case "MSSQL_AUTH":
			return "azure-access-token"
		default:
			return ""
		}
	}
	_, err := buildSecureConnectionStringFromEnvironment(getenv)
	if err == nil || !strings.Contains(err.Error(), "MSSQL_ACCESS_TOKEN") {
		t.Fatalf("err = %v", err)
	}
}

func TestAzureUnlinkedModesDoNotFallThroughToSQL(t *testing.T) {
	for _, mode := range []string{"azure-default", "azure-service-principal", "azure-managed-identity", "azure"} {
		t.Run(mode, func(t *testing.T) {
			getenv := func(k string) string {
				switch k {
				case "MSSQL_SERVER":
					return "sql.example"
				case "MSSQL_DATABASE":
					return "app"
				case "MSSQL_USER":
					return "sa"
				case "MSSQL_PASSWORD":
					return "secret"
				case "MSSQL_AUTH":
					return mode
				default:
					return ""
				}
			}
			conn, err := buildSecureConnectionStringFromEnvironment(getenv)
			if err == nil {
				t.Fatalf("mode %s built a DSN: %s", mode, conn)
			}
			if strings.Contains(err.Error(), "secret") {
				t.Fatal("credential leaked")
			}
		})
	}
}

func TestUnknownAuthIsRejected(t *testing.T) {
	getenv := func(k string) string {
		switch k {
		case "MSSQL_SERVER":
			return "sql.example"
		case "MSSQL_DATABASE":
			return "app"
		case "MSSQL_USER":
			return "sa"
		case "MSSQL_PASSWORD":
			return "secret"
		case "MSSQL_AUTH":
			return "kerberos"
		default:
			return ""
		}
	}
	if _, err := buildSecureConnectionStringFromEnvironment(getenv); err == nil {
		t.Fatal("unknown MSSQL_AUTH must not fall through to SQL authentication")
	}
}

func TestAzureCustomStringIgnoresInsecureOptIn(t *testing.T) {
	t.Setenv("MSSQL_ALLOW_INSECURE_TLS", "true")
	getenv := func(k string) string {
		switch k {
		case "MSSQL_CONNECTION_STRING":
			return "server=sql.example;database=app;encrypt=false;trustservercertificate=true"
		case "MSSQL_AUTH":
			return "azure-access-token"
		case "MSSQL_ACCESS_TOKEN":
			return "tok"
		default:
			return ""
		}
	}
	_, err := buildSecureConnectionStringFromEnvironment(getenv)
	if err == nil || !strings.Contains(err.Error(), "insecure TLS") {
		t.Fatalf("err = %v", err)
	}
}

func TestParseSoftMemoryLimit(t *testing.T) {
	if n, err := parseSoftMemoryLimitMB(""); err != nil || n != 0 {
		t.Fatalf("empty = %d %v", n, err)
	}
	if n, err := parseSoftMemoryLimitMB("256"); err != nil || n != 256 {
		t.Fatalf("256 = %d %v", n, err)
	}
	if _, err := parseSoftMemoryLimitMB("16"); err == nil {
		t.Fatal("below the floor must be rejected")
	}
	if _, err := parseSoftMemoryLimitMB("nope"); err == nil {
		t.Fatal("non-integer must be rejected")
	}
}
