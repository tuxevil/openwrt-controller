package services

import (
	"database/sql"
	"errors"
	"os"
	"testing"
	"time"

	"openwrt-controller/internal/database"
)

// Integration coverage for conversation archive/restore/delete. The
// lifecycle is SQL-backed like the daily-report test: gated behind a
// disposable PostgreSQL so unit runs stay hermetic.
func TestSentinelConversationArchiveLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("DATABASE_URL_TEST")
	if os.Getenv("OPENWRT_INTEGRATION_DB") != "1" || dsn == "" {
		t.Skip("requires disposable PostgreSQL")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	oldDB := database.DB
	database.DB = db
	defer func() { database.DB = oldDB }()
	schema := "tenant_convlife_" + time.Now().UTC().Format("20060102150405000000000")
	if err := database.RunTenantMigrations(schema); err != nil {
		t.Fatal(err)
	}
	quoted, err := database.SafeSQLSchemaIdent(schema)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Exec("DROP SCHEMA " + quoted + " CASCADE")

	first, err := CreateSentinelConversation(schema, "Primera sesión", "tester")
	if err != nil {
		t.Fatal(err)
	}
	second, err := CreateSentinelConversation(schema, "Segunda sesión", "tester")
	if err != nil {
		t.Fatal(err)
	}

	archived, err := SetSentinelConversationArchived(schema, first.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if archived.Status != SentinelConversationArchived {
		t.Fatalf("expected ARCHIVED status, got %q", archived.Status)
	}

	active, err := ListSentinelConversationsWithArchived(schema, 10, false)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].ID != second.ID {
		t.Fatalf("active list = %+v, want only the second conversation", active)
	}
	archivedList, err := ListSentinelConversationsWithArchived(schema, 10, true)
	if err != nil {
		t.Fatal(err)
	}
	if len(archivedList) != 1 || archivedList[0].ID != first.ID {
		t.Fatalf("archived list = %+v, want only the first conversation", archivedList)
	}

	if _, err := QueueSentinelMessageForSite(schema, first.ID, "hola", "", "tester"); !errors.Is(err, ErrSentinelConversationArchived) {
		t.Fatalf("queue on archived conversation err = %v, want ErrSentinelConversationArchived", err)
	}

	restored, err := SetSentinelConversationArchived(schema, first.ID, false)
	if err != nil {
		t.Fatal(err)
	}
	if restored.Status != SentinelConversationOpen {
		t.Fatalf("expected OPEN status after restore, got %q", restored.Status)
	}

	if err := DeleteSentinelConversation(schema, first.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := GetSentinelConversation(schema, first.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("get deleted conversation err = %v, want sql.ErrNoRows", err)
	}
	if err := DeleteSentinelConversation(schema, first.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("re-delete err = %v, want sql.ErrNoRows", err)
	}
}
