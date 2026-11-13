package main

import (
	"database/sql/driver"
	"fmt"
	"strings"

	mssql "github.com/microsoft/go-mssqldb"

	"mcp-go-mssql/internal/connectionsecurity"
)

// Azure authentication.
//
// azure-access-token uses the driver already imported by this module
// (NewAccessTokenConnector). It does not add Azure Identity. The token is
// never written into the DSN and is not logged.
//
// azure-default, azure-service-principal and azure-managed-identity need
// github.com/microsoft/go-mssqldb/azuread, which pulls Azure Identity. They
// are rejected rather than silently falling through to SQL authentication.
// Token authentication forces encrypt=true and trustservercertificate=false
// and does not honor MSSQL_ALLOW_INSECURE_TLS or DEVELOPER_MODE.

func rejectUnlinkedAzureAuth(auth string) error {
	switch auth {
	case "azure-default", "azure-service-principal", "azure-managed-identity":
		return fmt.Errorf("MSSQL_AUTH=%s is not linked in this build (it requires github.com/microsoft/go-mssqldb/azuread and Azure Identity). Use MSSQL_AUTH=azure-access-token with MSSQL_ACCESS_TOKEN. Token authentication forces encrypt=true and trustservercertificate=false", auth)
	case "azure":
		return fmt.Errorf("MSSQL_AUTH=azure is not a mode; use azure-access-token, sql, or integrated")
	default:
		return nil
	}
}

func azureAccessTokenDSN(server, port, database string) (string, error) {
	if database == "" {
		return "", fmt.Errorf("missing required environment variable for azure-access-token: MSSQL_DATABASE")
	}
	if port == "" {
		port = "1433"
	}
	connStr := fmt.Sprintf("server=%s;port=%s;database=%s;encrypt=true;trustservercertificate=false;connection timeout=30;command timeout=30",
		server, port, database)
	if violation := connectionsecurity.ProductionTLSViolation(connStr); violation != "" {
		return "", fmt.Errorf("azure-access-token: %s", violation)
	}
	return connStr, nil
}

func requireAzureAccessToken(getenv func(string) string) error {
	if strings.TrimSpace(getenv("MSSQL_ACCESS_TOKEN")) == "" {
		return fmt.Errorf("missing required environment variable for azure-access-token: MSSQL_ACCESS_TOKEN")
	}
	return nil
}

func refuseInsecureAzureDSN(connStr string) error {
	if violation := connectionsecurity.ProductionTLSViolation(connStr); violation != "" {
		return fmt.Errorf("azure-access-token: %s; token authentication refuses insecure TLS", violation)
	}
	return nil
}

// openSQLConnector opens the driver connector. Access-token mode never puts
// the token in the DSN. The provider closes over the startup value; rotating
// the token requires a process restart.
func openSQLConnector(getenv func(string) string, connStr string) (driver.Connector, error) {
	auth := strings.ToLower(strings.TrimSpace(getenv("MSSQL_AUTH")))
	if auth != "azure-access-token" {
		return mssql.NewConnector(connStr)
	}
	token := strings.TrimSpace(getenv("MSSQL_ACCESS_TOKEN"))
	if token == "" {
		return nil, fmt.Errorf("MSSQL_ACCESS_TOKEN is required for azure-access-token")
	}
	return mssql.NewAccessTokenConnector(connStr, func() (string, error) {
		if token == "" {
			return "", fmt.Errorf("empty access token")
		}
		return token, nil
	})
}
