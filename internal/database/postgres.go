package database

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"log"
	"os"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	_ "github.com/jackc/pgx/v5/stdlib"
	"golang.org/x/crypto/bcrypt"
)

var DB *sql.DB

func InitPostgres() error {
	dsn := os.Getenv("DATABASE_URL")
	if dsn == "" {
		return fmt.Errorf("DATABASE_URL environment variable is required (no default credentials allowed)")
	}

	db, err := sql.Open("pgx", dsn)
	if err != nil {
		return fmt.Errorf("failed to open pgx connection: %w", err)
	}

	// Pool tuning. Without explicit limits a chatty dashboard can exhaust
	// the connection pool and lock out background workers (alerts, vault
	// cron, threat-intel fetcher). The defaults below are conservative for
	// a single-tenant deployment; multi-tenant / large fleets should tune
	// via PG_MAX_OPEN_CONNS / PG_MAX_IDLE_CONNS.
	db.SetMaxOpenConns(25)
	db.SetMaxIdleConns(10)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(2 * time.Minute)

	// Retry loop for ping
	for i := 0; i < 10; i++ {
		if err := db.Ping(); err == nil {
			break
		}
		log.Printf("Waiting for postgres... (%d/10)", i+1)
		time.Sleep(2 * time.Second)
	}

	if err := db.Ping(); err != nil {
		return fmt.Errorf("failed to ping postgres after retries: %w", err)
	}

	DB = db
	log.Println("PostgreSQL initialized successfully")

	if err := createLandlordTables(); err != nil {
		return fmt.Errorf("failed to create landlord tables: %w", err)
	}

	if err := runMigrationsForAllTenants(); err != nil {
		log.Printf("Warning: tenant migrations failed: %v", err)
	}

	return nil
}

// ─── LANDLORD SCHEMA (public) ────────────────────────────────────────────────
// Global tables that live in the public schema: users, tenants, platform_settings, audit_logs

func createLandlordTables() error {
	query := `
	CREATE TABLE IF NOT EXISTS tenants (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		name VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		schema_alias VARCHAR(100) UNIQUE NOT NULL,
		is_active BOOLEAN DEFAULT true,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS users (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		username VARCHAR(100) UNIQUE NOT NULL,
		password_hash VARCHAR(255) NOT NULL,
		role VARCHAR(50) DEFAULT 'VIEWER',
		tenant_id UUID REFERENCES tenants(id),
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS platform_settings (
		id INT PRIMARY KEY DEFAULT 1,
		ai_engine_base_url VARCHAR(512) DEFAULT 'https://api.openai.com/v1',
		ai_engine_model VARCHAR(255) DEFAULT 'gpt-4o-mini',
		ai_engine_api_key TEXT DEFAULT '',
		sentinel_prompt TEXT DEFAULT 'You are a Fleet Security Analyst. Analyze this cross-device log stream. Look for coordinated attacks, lateral movements, or cascading hardware failures. If Device A shows a login failure and Device B shows a login success from the same IP, flag it as CRITICAL SUSPICION. Be technical, concise, and provide a ''Recommended Action''. The output must look like a high-level SOC report. No fluff.\n\nEnd your report with these two exact lines at the bottom for parsing:\nSEVERITY: [Critical, High, Medium, Low]\nDEVICES: [Device_Name_1, Device_Name_2]',
		telegram_bot_token VARCHAR(255) DEFAULT '',
		telegram_chat_id VARCHAR(255) DEFAULT '',
		global_surveys_public_lockdown BOOLEAN NOT NULL DEFAULT false,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		CHECK (id = 1)
	);

	CREATE TABLE IF NOT EXISTS audit_logs (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		username VARCHAR(100) NOT NULL,
		action VARCHAR(255) NOT NULL,
		resource_type VARCHAR(100),
		resource_id VARCHAR(255),
		payload TEXT,
		ip_addr VARCHAR(50),
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	INSERT INTO platform_settings (id) VALUES (1) ON CONFLICT (id) DO NOTHING;
	`
	_, err := DB.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to create landlord tables: %w", err)
	}

	// Idempotent landlord migrations
	landlordMigrations := []string{
		"ALTER TABLE users ADD COLUMN IF NOT EXISTS tenant_id UUID REFERENCES tenants(id)",
		"UPDATE users SET role = UPPER(role)",
		"ALTER TABLE platform_settings ADD COLUMN IF NOT EXISTS global_surveys_public_lockdown BOOLEAN NOT NULL DEFAULT false",
		"ALTER TABLE platform_settings ADD COLUMN IF NOT EXISTS ai_engine_base_url VARCHAR(512) DEFAULT 'https://api.openai.com/v1'",
		"ALTER TABLE platform_settings ADD COLUMN IF NOT EXISTS ai_engine_model VARCHAR(255) DEFAULT 'gpt-4o-mini'",
		"ALTER TABLE platform_settings ADD COLUMN IF NOT EXISTS ai_engine_api_key TEXT DEFAULT ''",
	}
	for _, m := range landlordMigrations {
		if _, err := DB.Exec(m); err != nil {
			return fmt.Errorf("landlord migration failed (%s): %w", m, err)
		}
	}

	if err := seedSuperAdminUser(); err != nil {
		return err
	}

	return nil
}

// ─── TENANT SCHEMA (isolated) ────────────────────────────────────────────────
// All operational tables are created inside the tenant-specific schema.

// RunTenantMigrations creates all operational tables inside the given schema.
// schemaAlias should be the full schema name (e.g., "tenant_example").
func RunTenantMigrations(schemaAlias string) error {
	safeSchema, err := SafeSchemaIdent(schemaAlias)
	if err != nil {
		return fmt.Errorf("invalid schema alias: %s", schemaAlias)
	}
	schemaAlias = safeSchema

	// CREATE SCHEMA cannot use a value placeholder for its identifier. Quote the
	// already-validated identifier with pgx's identifier sanitizer instead of
	// interpolating the raw tenant input.
	sqlSchema := pgx.Identifier{schemaAlias}.Sanitize()
	_, err = DB.Exec(fmt.Sprintf("CREATE SCHEMA IF NOT EXISTS %s", sqlSchema))
	if err != nil {
		return fmt.Errorf("failed to create schema %s: %w", schemaAlias, err)
	}

	return createTenantTables(schemaAlias)
}

func createTenantTables(schema string) error {
	safeSchema, err := SafeSchemaIdent(schema)
	if err != nil {
		return fmt.Errorf("invalid tenant schema: %s", schema)
	}
	schema = safeSchema

	// The DDL below runs with the validated tenant schema as the transaction's
	// search_path, so the SQL template itself contains no dynamic identifiers.
	quotedSchema := pgx.Identifier{schema}.Sanitize()

	query := `
	CREATE TABLE IF NOT EXISTS controllers (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		name VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		mac VARCHAR(50) UNIQUE,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS sites (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		controller_id UUID REFERENCES controllers(id),
		name VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS devices (
		id VARCHAR(50) PRIMARY KEY,
		site_id UUID REFERENCES sites(id),
		name VARCHAR(255),
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		model VARCHAR(255),
		status VARCHAR(50),
		state_json JSONB,
		device_token VARCHAR(255),
		last_config_pulled_at TIMESTAMP WITH TIME ZONE,
		desired_generation BIGINT NOT NULL DEFAULT 0,
		observed_generation BIGINT NOT NULL DEFAULT 0,
		last_successful_generation BIGINT NOT NULL DEFAULT 0,
		capabilities JSONB,
		capabilities_updated_at TIMESTAMP WITH TIME ZONE,
		pending_operation JSONB,
		last_operation JSONB,
		pending_change_set JSONB,
		last_change_set JSONB,
		last_seen_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS wlans (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID REFERENCES sites(id),
		ssid VARCHAR(255) NOT NULL,
		security VARCHAR(50) NOT NULL,
		password VARCHAR(255),
		enabled BOOLEAN DEFAULT true,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		ieee80211w VARCHAR(10) DEFAULT '0',
		auth_server VARCHAR(50),
		auth_secret VARCHAR(255),
		dynamic_vlan VARCHAR(10) DEFAULT '0',
		band VARCHAR(50) DEFAULT 'both',
		target_mode VARCHAR(50) DEFAULT 'all',
		roaming_enabled BOOLEAN DEFAULT false,
		ieee80211k BOOLEAN DEFAULT false,
		ieee80211v BOOLEAN DEFAULT false
	);

	CREATE TABLE IF NOT EXISTS device_wlans (

		wlan_id UUID REFERENCES wlans(id) ON DELETE CASCADE,

		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE CASCADE,

		PRIMARY KEY (wlan_id, device_id)

	);

	CREATE TABLE IF NOT EXISTS site_settings (
		site_id UUID PRIMARY KEY REFERENCES sites(id),
		dns_servers VARCHAR(255) DEFAULT '9.9.9.9,1.1.1.1',
		dhcp_server BOOLEAN DEFAULT true,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS incidents (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID REFERENCES sites(id),
		device_id VARCHAR(50) REFERENCES devices(id),
		incident_type VARCHAR(50) NOT NULL,
		severity VARCHAR(20) NOT NULL,
		status VARCHAR(20) DEFAULT 'OPEN',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		resolved_at TIMESTAMP WITH TIME ZONE
	);

	CREATE TABLE IF NOT EXISTS vpn_meshes (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		name VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		topology VARCHAR(50) DEFAULT 'hub_and_spoke',
		hub_device_id VARCHAR(50) REFERENCES devices(id),
		subnet VARCHAR(50) DEFAULT '10.9.0.0/24',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS vpn_mesh_nodes (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		mesh_id UUID REFERENCES vpn_meshes(id) ON DELETE CASCADE,
		device_id VARCHAR(50) REFERENCES devices(id),
		role VARCHAR(50) DEFAULT 'spoke',
		private_key VARCHAR(255) NOT NULL,
		public_key VARCHAR(255) NOT NULL,
		listen_port INT DEFAULT 51821,
		internal_ip VARCHAR(50) NOT NULL,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		UNIQUE (mesh_id, device_id),
		UNIQUE (mesh_id, internal_ip)
	);

	CREATE TABLE IF NOT EXISTS profiles (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		name VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		description TEXT,
		config_json JSONB DEFAULT '{}',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS backups (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		device_id VARCHAR(50) REFERENCES devices(id),
		checksum VARCHAR(64) NOT NULL,
		content BYTEA,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS firmwares (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		filename VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		version VARCHAR(50),
		model_compatibility VARCHAR(50),
		data BYTEA,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS agent_versions (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		version_hash VARCHAR(64) UNIQUE NOT NULL,
		version_number BIGINT NOT NULL DEFAULT 0,
		script_content TEXT NOT NULL,
		is_active BOOLEAN DEFAULT false,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS system_logs (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE CASCADE,
		log_timestamp TIMESTAMP WITH TIME ZONE NOT NULL,
		severity VARCHAR(20) NOT NULL,
		message TEXT NOT NULL,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		UNIQUE (device_id, log_timestamp, message)
	);

	CREATE EXTENSION IF NOT EXISTS pg_trgm;
	CREATE INDEX IF NOT EXISTS trgm_idx_system_logs_message ON system_logs USING gin (message gin_trgm_ops);
	-- Composite B-tree for the dedup check in InsertDeviceLogs
	-- (WHERE NOT EXISTS (... device_id, log_timestamp, message)).
	-- Without this index, every telemetry POST triggers a full table
	-- scan on system_logs and pegs CPU once the table grows past a
	-- few hundred thousand rows. Index-only lookups collapse the
	-- dedup to O(log n).
	CREATE INDEX IF NOT EXISTS idx_system_logs_dedup
		ON system_logs (device_id, log_timestamp, message);
	-- btree on created_at so the retention sweep (DELETE older than N days)
	-- can range-scan instead of seq-scanning the whole table.
	CREATE INDEX IF NOT EXISTS idx_system_logs_created_at
		ON system_logs (created_at);
	-- Composite B-tree for the dedup check in InsertDeviceLogs
	-- (WHERE NOT EXISTS (... device_id, log_timestamp, message)).
	-- Without this index, every telemetry POST triggers a full table
	-- scan on system_logs and pegs CPU once the table grows past a
	-- few hundred thousand rows. Index-only lookups collapse the
	-- dedup to O(log n).
	CREATE INDEX IF NOT EXISTS idx_system_logs_dedup
		ON system_logs (device_id, log_timestamp, message);
	-- btree on created_at so the retention sweep (DELETE older than N days)
	-- can range-scan instead of seq-scanning the whole table.
	CREATE INDEX IF NOT EXISTS idx_system_logs_created_at
		ON system_logs (created_at);

	CREATE TABLE IF NOT EXISTS client_hostnames (
		mac VARCHAR(50) PRIMARY KEY,
		site_id UUID REFERENCES sites(id),
		hostname VARCHAR(255) NOT NULL,
		latitude NUMERIC(10, 6),
		longitude NUMERIC(10, 6),
		trusted BOOLEAN NOT NULL DEFAULT false,
		trusted_label VARCHAR(255) DEFAULT '',
		trusted_reason TEXT DEFAULT '',
		trusted_by VARCHAR(100) DEFAULT '',
		trusted_at TIMESTAMP WITH TIME ZONE,
		trust_expires_at TIMESTAMP WITH TIME ZONE,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS ai_insights (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		correlation_id VARCHAR(100),
		diagnosis TEXT,
		severity VARCHAR(20),
		involved_devices JSONB,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS sentinel_conversations (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		title VARCHAR(200) NOT NULL,
		status VARCHAR(32) NOT NULL DEFAULT 'OPEN',
		created_by VARCHAR(100) NOT NULL DEFAULT '',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS sentinel_messages (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		conversation_id UUID NOT NULL REFERENCES sentinel_conversations(id) ON DELETE CASCADE,
		role VARCHAR(20) NOT NULL,
		content TEXT NOT NULL,
		metadata JSONB NOT NULL DEFAULT '{}',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_messages_conversation ON sentinel_messages(conversation_id, created_at);

	CREATE TABLE IF NOT EXISTS sentinel_runs (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		conversation_id UUID NOT NULL REFERENCES sentinel_conversations(id) ON DELETE CASCADE,
		site_id UUID REFERENCES sites(id) ON DELETE SET NULL,
		query TEXT NOT NULL,
		status VARCHAR(20) NOT NULL DEFAULT 'QUEUED',
		answer TEXT,
		evidence JSONB NOT NULL DEFAULT '[]',
		proposal_id UUID,
		error TEXT,
		created_by VARCHAR(100) NOT NULL DEFAULT '',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		CHECK (status IN ('QUEUED','RUNNING','COMPLETED','FAILED'))
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_runs_conversation ON sentinel_runs(conversation_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS sentinel_cases (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		fingerprint VARCHAR(512) NOT NULL,
		source VARCHAR(80) NOT NULL,
		site_id UUID REFERENCES sites(id) ON DELETE SET NULL,
		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE SET NULL,
		severity VARCHAR(20) NOT NULL DEFAULT 'MEDIUM',
		status VARCHAR(32) NOT NULL DEFAULT 'OPEN',
		title VARCHAR(255) NOT NULL,
		summary TEXT NOT NULL DEFAULT '',
		evidence JSONB NOT NULL DEFAULT '[]',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		resolved_at TIMESTAMP WITH TIME ZONE
	);
	ALTER TABLE sentinel_cases ADD COLUMN IF NOT EXISTS acknowledged_at TIMESTAMPTZ;
	ALTER TABLE sentinel_cases ADD COLUMN IF NOT EXISTS acknowledged_by TEXT;
	CREATE INDEX IF NOT EXISTS idx_sentinel_cases_status_updated ON sentinel_cases(status, updated_at DESC);
	CREATE INDEX IF NOT EXISTS idx_sentinel_cases_fingerprint ON sentinel_cases(fingerprint);

	CREATE TABLE IF NOT EXISTS sentinel_notes (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID REFERENCES sites(id) ON DELETE CASCADE,
		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE CASCADE,
		title VARCHAR(200) NOT NULL,
		content TEXT NOT NULL,
		created_by VARCHAR(100) NOT NULL DEFAULT '',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_notes_scope ON sentinel_notes(site_id, device_id, updated_at DESC);

	CREATE TABLE IF NOT EXISTS sentinel_ignore_rules (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID REFERENCES sites(id) ON DELETE CASCADE,
		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE CASCADE,
		source VARCHAR(64) NOT NULL DEFAULT '*',
		match_type VARCHAR(64) NOT NULL DEFAULT '',
		src_ip VARCHAR(64) NOT NULL DEFAULT '',
		dst_ip VARCHAR(64) NOT NULL DEFAULT '',
		dst_port INTEGER NOT NULL DEFAULT 0,
		reason TEXT NOT NULL DEFAULT '',
		enabled BOOLEAN NOT NULL DEFAULT TRUE,
		created_by VARCHAR(100) NOT NULL DEFAULT '',
		expires_at TIMESTAMP WITH TIME ZONE,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_ignore_rules_active ON sentinel_ignore_rules(enabled, source, expires_at);

	CREATE TABLE IF NOT EXISTS sentinel_proposals (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		case_id UUID REFERENCES sentinel_cases(id) ON DELETE SET NULL,
		conversation_id UUID REFERENCES sentinel_conversations(id) ON DELETE SET NULL,
		device_id VARCHAR(50) NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
		config VARCHAR(50) NOT NULL,
		summary TEXT NOT NULL,
		plan JSONB NOT NULL,
		status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
		blocked_reason TEXT,
		created_by VARCHAR(100) NOT NULL DEFAULT '',
		approved_by VARCHAR(100),
		approved_at TIMESTAMP WITH TIME ZONE,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
		CHECK (status IN ('PENDING','APPROVING','APPROVED','REJECTED','BLOCKED','FAILED'))
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_proposals_status ON sentinel_proposals(status, created_at DESC);

	CREATE TABLE IF NOT EXISTS sentinel_notifications (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		event VARCHAR(64) NOT NULL,
		severity VARCHAR(32) NOT NULL DEFAULT 'HIGH',
		priority VARCHAR(32) NOT NULL DEFAULT 'normal',
		title TEXT NOT NULL,
		body TEXT NOT NULL DEFAULT '',
		site_id UUID REFERENCES sites(id) ON DELETE CASCADE,
		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE CASCADE,
		case_id UUID REFERENCES sentinel_cases(id) ON DELETE SET NULL,
		proposal_id UUID REFERENCES sentinel_proposals(id) ON DELETE SET NULL,
		dedupe_key TEXT NOT NULL DEFAULT '',
		status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
		attempts INTEGER NOT NULL DEFAULT 0,
		last_error TEXT NOT NULL DEFAULT '',
		next_attempt_at TIMESTAMP WITH TIME ZONE,
		ha_delivered_at TIMESTAMP WITH TIME ZONE,
		telegram_delivered_at TIMESTAMP WITH TIME ZONE,
		browser_ack_at TIMESTAMP WITH TIME ZONE,
		acknowledged_by VARCHAR(100) NOT NULL DEFAULT '',
		acknowledged_at TIMESTAMP WITH TIME ZONE,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		CHECK (status IN ('PENDING','DELIVERED','ACKNOWLEDGED','FAILED'))
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_notifications_dedupe ON sentinel_notifications(dedupe_key, created_at DESC);
	CREATE INDEX IF NOT EXISTS idx_sentinel_notifications_unread ON sentinel_notifications(browser_ack_at, created_at DESC);

	CREATE TABLE IF NOT EXISTS sentinel_verifications (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		proposal_id UUID NOT NULL REFERENCES sentinel_proposals(id) ON DELETE CASCADE,
		case_id UUID REFERENCES sentinel_cases(id) ON DELETE SET NULL,
		device_id VARCHAR(50) NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
		site_id UUID REFERENCES sites(id) ON DELETE SET NULL,
		target_generation BIGINT NOT NULL DEFAULT 0,
		baseline JSONB NOT NULL DEFAULT '{}',
		expected JSONB NOT NULL DEFAULT '{}',
		status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
		outcome VARCHAR(32) NOT NULL DEFAULT '',
		checks JSONB NOT NULL DEFAULT '{}',
		due_at TIMESTAMP WITH TIME ZONE NOT NULL,
		evaluated_at TIMESTAMP WITH TIME ZONE,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		CHECK (status IN ('PENDING','SUCCESS','NEUTRAL','REGRESSION','INCONCLUSIVE','FAILED'))
	);
	CREATE INDEX IF NOT EXISTS idx_sentinel_verifications_due ON sentinel_verifications(status, due_at);

	CREATE TABLE IF NOT EXISTS shaping_rules (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		device_id VARCHAR(50) REFERENCES devices(id) ON DELETE CASCADE,
		mac VARCHAR(50) NOT NULL,
		rate_mbytes INT NOT NULL,
		expires_at TIMESTAMP WITH TIME ZONE,
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(device_id, mac)
	);

	CREATE TABLE IF NOT EXISTS threat_intel_meta (
		id SERIAL PRIMARY KEY,
		fetched_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		ip_count INTEGER NOT NULL DEFAULT 0,
		sources_count INTEGER NOT NULL DEFAULT 0
	);

	CREATE TABLE IF NOT EXISTS site_configs (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID REFERENCES sites(id) ON DELETE CASCADE UNIQUE,
		enable_global_ssid BOOLEAN DEFAULT true,
		sqm_cake_enabled BOOLEAN DEFAULT false,
		sqm_section VARCHAR(64) DEFAULT '',
		sqm_interface VARCHAR(64) DEFAULT '',
		sqm_download INTEGER DEFAULT 0,
		sqm_upload INTEGER DEFAULT 0,
		dpi_enabled BOOLEAN DEFAULT false,
		secure_tunnel_enabled BOOLEAN DEFAULT true,
		tailscale_enabled BOOLEAN DEFAULT false,
		tailscale_auth_key VARCHAR(255) DEFAULT '',
		global_ssid VARCHAR(255) DEFAULT '',
		global_wpa_key VARCHAR(255) DEFAULT '',
		global_encryption VARCHAR(50) DEFAULT 'psk2',
		lan_ipaddr VARCHAR(50) DEFAULT '192.168.1.1',
		lan_netmask VARCHAR(50) DEFAULT '255.255.255.0',
		dhcp_start INT DEFAULT 100,
		dhcp_limit INT DEFAULT 150,
		dhcp_leasetime VARCHAR(20) DEFAULT '12h',
		dns_primary VARCHAR(50) DEFAULT '9.9.9.9',
		dns_secondary VARCHAR(50) DEFAULT '1.1.1.1',
		timezone VARCHAR(100) DEFAULT 'UTC',
		hostname_prefix VARCHAR(100) DEFAULT 'nerve',
		firewall_syn_flood BOOLEAN DEFAULT true,
		firewall_drop_invalid BOOLEAN DEFAULT true,
		dropbear_port INT DEFAULT 22,
		dropbear_password_auth BOOLEAN DEFAULT true,
		dhcp_reservations JSONB DEFAULT '[]',
		port_forwarding_rules JSONB DEFAULT '[]',
		topology_metadata JSONB DEFAULT '{}',
		benchmark_baseline JSONB DEFAULT '{}',
		health_checks JSONB DEFAULT '[]',
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	CREATE TABLE IF NOT EXISTS rollout_runs (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		generation BIGINT NOT NULL,
		status VARCHAR(32) NOT NULL,
		claim_token UUID,
		worker_token UUID,
		worker_lease_until TIMESTAMP WITH TIME ZONE,
		worker_cursor INT NOT NULL DEFAULT 0,
		plan_hash CHAR(64) NOT NULL,
		requested_by VARCHAR(100) NOT NULL DEFAULT '',
		target_device_ids JSONB NOT NULL DEFAULT '[]',
		plan JSONB NOT NULL DEFAULT '{}',
		results JSONB NOT NULL DEFAULT '[]',
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		UNIQUE(site_id, generation)
	);
	CREATE INDEX IF NOT EXISTS idx_rollout_runs_site_created ON rollout_runs(site_id, created_at DESC);

	CREATE TABLE IF NOT EXISTS guest_vouchers (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID REFERENCES sites(id),
		code VARCHAR(10) UNIQUE NOT NULL,
		duration_minutes INT NOT NULL,
		quota_mb INT,
		is_used BOOLEAN DEFAULT false,
		used_by_mac VARCHAR(50),
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		expires_at TIMESTAMP WITH TIME ZONE,
		used_at TIMESTAMP WITH TIME ZONE
	);

	CREATE TABLE IF NOT EXISTS portal_settings (
		site_id UUID PRIMARY KEY REFERENCES sites(id),
		enabled BOOLEAN DEFAULT false,
		welcome_text TEXT,
		terms_text TEXT,
		bg_color VARCHAR(20) DEFAULT '#0a0a0a',
		logo_url TEXT,
		redirect_url TEXT,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);

	-- ── WIFI_SURVEY / Site-wide RF surveyor mode ─────────────────────────
	-- One row per survey. Tokens are stored hashed; the raw token is
	-- only returned ONCE at survey creation. The surveyor cell phone
	-- authenticates with X-Survey-Token (constant-time compared).
	CREATE TABLE IF NOT EXISTS wifi_surveys (
		id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
		site_id UUID NOT NULL REFERENCES sites(id) ON DELETE CASCADE,
		name TEXT NOT NULL DEFAULT '',
		surveyor_mac VARCHAR(50),
		surveyor_label TEXT,
		status VARCHAR(20) NOT NULL DEFAULT 'pending',
		access_mode VARCHAR(20) NOT NULL DEFAULT 'authenticated'
			CHECK (access_mode IN ('authenticated','public')),
		survey_token_hash TEXT,
		token_first_used_at TIMESTAMP WITH TIME ZONE,
		token_first_ip INET,
		token_first_ua TEXT,
		token_revoked_at TIMESTAMP WITH TIME ZONE,
		token_rotated_at TIMESTAMP WITH TIME ZONE,
		started_at TIMESTAMP WITH TIME ZONE,
		ended_at TIMESTAMP WITH TIME ZONE,
		created_by VARCHAR(100),
		created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
		updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_wifi_surveys_site ON wifi_surveys(site_id);
	CREATE INDEX IF NOT EXISTS idx_wifi_surveys_status ON wifi_surveys(status);

	-- Correlated samples: (GPS from cell phone) + (signal from AP at that time).
	-- Written by the survey_worker after pairing GPS samples with the most
	-- recent client_signal InfluxDB point for the surveyor MAC.
	CREATE TABLE IF NOT EXISTS wifi_survey_points (
		id BIGSERIAL PRIMARY KEY,
		survey_id UUID NOT NULL REFERENCES wifi_surveys(id) ON DELETE CASCADE,
		ap_id VARCHAR(50) NOT NULL,
		lat DOUBLE PRECISION,
		lon DOUBLE PRECISION,
		accuracy_m REAL,
		signal_dbm REAL,
		noise_dbm REAL,
		snr REAL,
		bssid VARCHAR(50),
		neighbor_aps JSONB DEFAULT '[]',
		captured_at TIMESTAMP WITH TIME ZONE NOT NULL,
		client_sample_id VARCHAR(64),
		missing_reason VARCHAR(40) NOT NULL DEFAULT '',
		reporting_aps_count INTEGER,
		total_aps_count INTEGER,
		silent_aps JSONB NOT NULL DEFAULT '[]',
		probe_rtt_ms REAL,
		probe_jitter_ms REAL,
		probe_loss_pct REAL
	);
	CREATE INDEX IF NOT EXISTS idx_wifi_survey_points_survey_captured
		ON wifi_survey_points(survey_id, captured_at);
	`

	tx, err := DB.Begin()
	if err != nil {
		return fmt.Errorf("failed to begin tenant table migration in %s: %w", schema, err)
	}
	defer tx.Rollback()

	var configuredPath string
	if err := tx.QueryRow("SELECT set_config('search_path', $1, true)", schema+", public").Scan(&configuredPath); err != nil {
		return fmt.Errorf("failed to set tenant search_path for %s: %w", schema, err)
	}
	_, err = tx.Exec(query)
	if err != nil {
		return fmt.Errorf("failed to create tenant tables in %s: %w", schema, err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("failed to commit tenant table migration in %s: %w", schema, err)
	}

	// Idempotent tenant-schema migrations
	migrations := []string{
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS device_token VARCHAR(255)", quotedSchema),
		// Create the unique constraint before dropping the historical non-unique
		// index. Duplicate tokens therefore fail closed instead of being silently
		// assigned to an arbitrary device.
		fmt.Sprintf("CREATE UNIQUE INDEX IF NOT EXISTS uq_devices_device_token ON %s.devices(device_token) WHERE device_token IS NOT NULL", quotedSchema),
		fmt.Sprintf("DROP INDEX IF EXISTS %s.idx_devices_device_token", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_config_pulled_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_ip VARCHAR(50)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS agent_version VARCHAR(64)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS wg_pubkey VARCHAR(255)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS wg_privkey VARCHAR(255)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS wg_ip VARCHAR(50)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS profile_id UUID REFERENCES %s.profiles(id)", quotedSchema, quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS wg_endpoint VARCHAR(255)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS wg_pubkey VARCHAR(255)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS wg_privkey VARCHAR(255)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS api_key TEXT UNIQUE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS enrollment_token_hash CHAR(64)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS enrollment_token_expires_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sites_enrollment_token_hash ON %s.sites(enrollment_token_hash) WHERE enrollment_token_hash IS NOT NULL", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.device_enrollment_nonces (
			site_id UUID NOT NULL REFERENCES %s.sites(id) ON DELETE CASCADE,
			nonce_hash CHAR(64) NOT NULL,
			device_id VARCHAR(50) NOT NULL REFERENCES %s.devices(id) ON DELETE CASCADE,
			created_at TIMESTAMP WITH TIME ZONE NOT NULL DEFAULT CURRENT_TIMESTAMP,
			expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
			PRIMARY KEY (site_id, nonce_hash)
		)`, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_device_enrollment_nonces_device ON %s.device_enrollment_nonces(site_id, device_id)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.agent_versions ADD COLUMN IF NOT EXISTS site_id UUID REFERENCES %s.sites(id)", quotedSchema, quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.ai_insights ADD COLUMN IF NOT EXISTS llm_model VARCHAR(255)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.ai_insights ADD COLUMN IF NOT EXISTS tokens_used INT DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS auto_adopt BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sites ADD COLUMN IF NOT EXISTS threat_shield_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS threat_shield_drops BIGINT DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS device_role VARCHAR(50) DEFAULT 'AP'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_rollout_status VARCHAR(32)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_rollout_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_health_check_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS desired_generation BIGINT NOT NULL DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS observed_generation BIGINT NOT NULL DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_successful_generation BIGINT NOT NULL DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS capabilities JSONB", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS capabilities_updated_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS pending_operation JSONB", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_operation JSONB", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS pending_change_set JSONB", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS last_change_set JSONB", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.rollout_runs ADD COLUMN IF NOT EXISTS plan JSONB NOT NULL DEFAULT '{}'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.rollout_runs ADD COLUMN IF NOT EXISTS claim_token UUID", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.rollout_runs ADD COLUMN IF NOT EXISTS worker_token UUID", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.rollout_runs ADD COLUMN IF NOT EXISTS worker_lease_until TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.rollout_runs ADD COLUMN IF NOT EXISTS worker_cursor INT NOT NULL DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.agent_versions ADD COLUMN IF NOT EXISTS version_number BIGINT NOT NULL DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.client_hostnames ADD COLUMN IF NOT EXISTS trusted BOOLEAN NOT NULL DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.client_hostnames ADD COLUMN IF NOT EXISTS trusted_label VARCHAR(255) DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.client_hostnames ADD COLUMN IF NOT EXISTS trusted_reason TEXT DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.client_hostnames ADD COLUMN IF NOT EXISTS trusted_by VARCHAR(100) DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.client_hostnames ADD COLUMN IF NOT EXISTS trusted_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.client_hostnames ADD COLUMN IF NOT EXISTS trust_expires_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_client_hostnames_trusted ON %s.client_hostnames(site_id, trusted, trust_expires_at)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wlans ADD COLUMN IF NOT EXISTS roaming_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wlans ADD COLUMN IF NOT EXISTS ieee80211k BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wlans ADD COLUMN IF NOT EXISTS ieee80211v BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wlans ADD COLUMN IF NOT EXISTS band VARCHAR(50) DEFAULT 'both'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wlans ADD COLUMN IF NOT EXISTS target_mode VARCHAR(50) DEFAULT 'all'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS dhcp_reservations JSONB DEFAULT '[]'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS port_forwarding_rules JSONB DEFAULT '[]'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS topology_metadata JSONB DEFAULT '{}'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS benchmark_baseline JSONB DEFAULT '{}'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS health_checks JSONB DEFAULT '[]'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS threat_shield_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS guest_portal_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS sqm_cake_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS sqm_section VARCHAR(64) DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS sqm_interface VARCHAR(64) DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS sqm_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS sqm_download INTEGER DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS sqm_upload INTEGER DEFAULT 0", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS dpi_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS secure_tunnel_enabled BOOLEAN DEFAULT true", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS tailscale_enabled BOOLEAN DEFAULT false", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS tailscale_auth_key VARCHAR(255) DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS wan_interfaces JSONB DEFAULT '[]'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS allow_public_surveys BOOLEAN NOT NULL DEFAULT false", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_conversations (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), title VARCHAR(200) NOT NULL,
			status VARCHAR(32) NOT NULL DEFAULT 'OPEN', created_by VARCHAR(100) NOT NULL DEFAULT '',
			created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP)`, quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_messages (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), conversation_id UUID NOT NULL REFERENCES %s.sentinel_conversations(id) ON DELETE CASCADE,
			role VARCHAR(20) NOT NULL, content TEXT NOT NULL, metadata JSONB NOT NULL DEFAULT '{}',
			created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP)`, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_messages_conversation ON %s.sentinel_messages(conversation_id, created_at)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_runs (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), conversation_id UUID NOT NULL REFERENCES %s.sentinel_conversations(id) ON DELETE CASCADE,
			site_id UUID REFERENCES %s.sites(id) ON DELETE SET NULL,
			query TEXT NOT NULL, status VARCHAR(20) NOT NULL DEFAULT 'QUEUED', answer TEXT, evidence JSONB NOT NULL DEFAULT '[]',
			proposal_id UUID, error TEXT, created_by VARCHAR(100) NOT NULL DEFAULT '', created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP, CHECK (status IN ('QUEUED','RUNNING','COMPLETED','FAILED')) )`, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sentinel_runs ADD COLUMN IF NOT EXISTS site_id UUID", quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_runs_conversation ON %s.sentinel_runs(conversation_id, created_at DESC)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_cases (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), fingerprint VARCHAR(512) NOT NULL, source VARCHAR(80) NOT NULL,
			site_id UUID REFERENCES %s.sites(id) ON DELETE SET NULL, device_id VARCHAR(50) REFERENCES %s.devices(id) ON DELETE SET NULL,
			severity VARCHAR(20) NOT NULL DEFAULT 'MEDIUM', status VARCHAR(32) NOT NULL DEFAULT 'OPEN', title VARCHAR(255) NOT NULL,
			summary TEXT NOT NULL DEFAULT '', evidence JSONB NOT NULL DEFAULT '[]', created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP, resolved_at TIMESTAMP WITH TIME ZONE)`, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_daily_reports (
			report_day DATE PRIMARY KEY,
			generated_at TIMESTAMPTZ NOT NULL,
			opened INTEGER NOT NULL,
			resolved INTEGER NOT NULL,
			devices INTEGER NOT NULL,
			fresh_devices INTEGER NOT NULL
		)`, quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sentinel_cases ADD COLUMN IF NOT EXISTS acknowledged_at TIMESTAMPTZ", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.sentinel_cases ADD COLUMN IF NOT EXISTS acknowledged_by TEXT", quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_cases_status_updated ON %s.sentinel_cases(status, updated_at DESC)", quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_cases_fingerprint ON %s.sentinel_cases(fingerprint)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_notes (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), site_id UUID REFERENCES %s.sites(id) ON DELETE CASCADE,
			device_id VARCHAR(50) REFERENCES %s.devices(id) ON DELETE CASCADE, title VARCHAR(200) NOT NULL, content TEXT NOT NULL,
			created_by VARCHAR(100) NOT NULL DEFAULT '', created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP)`, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_notes_scope ON %s.sentinel_notes(site_id, device_id, updated_at DESC)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_ignore_rules (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), site_id UUID REFERENCES %s.sites(id) ON DELETE CASCADE,
			device_id VARCHAR(50) REFERENCES %s.devices(id) ON DELETE CASCADE,
			source VARCHAR(64) NOT NULL DEFAULT '*', match_type VARCHAR(64) NOT NULL DEFAULT '',
			src_ip VARCHAR(64) NOT NULL DEFAULT '', dst_ip VARCHAR(64) NOT NULL DEFAULT '',
			dst_port INTEGER NOT NULL DEFAULT 0, reason TEXT NOT NULL DEFAULT '',
			enabled BOOLEAN NOT NULL DEFAULT TRUE, created_by VARCHAR(100) NOT NULL DEFAULT '',
			expires_at TIMESTAMP WITH TIME ZONE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP)`, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_ignore_rules_active ON %s.sentinel_ignore_rules(enabled, source, expires_at)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_proposals (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), case_id UUID REFERENCES %s.sentinel_cases(id) ON DELETE SET NULL,
			conversation_id UUID REFERENCES %s.sentinel_conversations(id) ON DELETE SET NULL, device_id VARCHAR(50) NOT NULL REFERENCES %s.devices(id) ON DELETE CASCADE,
			config VARCHAR(50) NOT NULL, summary TEXT NOT NULL, plan JSONB NOT NULL, status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
			blocked_reason TEXT, created_by VARCHAR(100) NOT NULL DEFAULT '', approved_by VARCHAR(100), approved_at TIMESTAMP WITH TIME ZONE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP, expires_at TIMESTAMP WITH TIME ZONE NOT NULL,
			CHECK (status IN ('PENDING','APPROVING','APPROVED','REJECTED','BLOCKED','FAILED')) )`, quotedSchema, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_proposals_status ON %s.sentinel_proposals(status, created_at DESC)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_notifications (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), event VARCHAR(64) NOT NULL,
			severity VARCHAR(32) NOT NULL DEFAULT 'HIGH', priority VARCHAR(32) NOT NULL DEFAULT 'normal',
			title TEXT NOT NULL, body TEXT NOT NULL DEFAULT '', site_id UUID REFERENCES %s.sites(id) ON DELETE CASCADE,
			device_id VARCHAR(50) REFERENCES %s.devices(id) ON DELETE CASCADE,
			case_id UUID REFERENCES %s.sentinel_cases(id) ON DELETE SET NULL,
			proposal_id UUID REFERENCES %s.sentinel_proposals(id) ON DELETE SET NULL,
			dedupe_key TEXT NOT NULL DEFAULT '', status VARCHAR(32) NOT NULL DEFAULT 'PENDING', attempts INTEGER NOT NULL DEFAULT 0,
			last_error TEXT NOT NULL DEFAULT '', next_attempt_at TIMESTAMP WITH TIME ZONE, ha_delivered_at TIMESTAMP WITH TIME ZONE,
			telegram_delivered_at TIMESTAMP WITH TIME ZONE, browser_ack_at TIMESTAMP WITH TIME ZONE,
			acknowledged_by VARCHAR(100) NOT NULL DEFAULT '', acknowledged_at TIMESTAMP WITH TIME ZONE,
			created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP, updated_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			CHECK (status IN ('PENDING','DELIVERED','ACKNOWLEDGED','FAILED')) )`, quotedSchema, quotedSchema, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_notifications_dedupe ON %s.sentinel_notifications(dedupe_key, created_at DESC)", quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_notifications_unread ON %s.sentinel_notifications(browser_ack_at, created_at DESC)", quotedSchema),
		fmt.Sprintf(`CREATE TABLE IF NOT EXISTS %s.sentinel_verifications (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(), proposal_id UUID NOT NULL REFERENCES %s.sentinel_proposals(id) ON DELETE CASCADE,
			case_id UUID REFERENCES %s.sentinel_cases(id) ON DELETE SET NULL, device_id VARCHAR(50) NOT NULL REFERENCES %s.devices(id) ON DELETE CASCADE,
			site_id UUID REFERENCES %s.sites(id) ON DELETE SET NULL, target_generation BIGINT NOT NULL DEFAULT 0,
			baseline JSONB NOT NULL DEFAULT '{}', expected JSONB NOT NULL DEFAULT '{}', status VARCHAR(32) NOT NULL DEFAULT 'PENDING',
			outcome VARCHAR(32) NOT NULL DEFAULT '', checks JSONB NOT NULL DEFAULT '{}', due_at TIMESTAMP WITH TIME ZONE NOT NULL,
			evaluated_at TIMESTAMP WITH TIME ZONE, created_at TIMESTAMP WITH TIME ZONE DEFAULT CURRENT_TIMESTAMP,
			CHECK (status IN ('PENDING','SUCCESS','NEUTRAL','REGRESSION','INCONCLUSIVE','FAILED')) )`, quotedSchema, quotedSchema, quotedSchema, quotedSchema, quotedSchema),
		fmt.Sprintf("CREATE INDEX IF NOT EXISTS idx_sentinel_verifications_due ON %s.sentinel_verifications(status, due_at)", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS client_sample_id VARCHAR(64)", quotedSchema),
		fmt.Sprintf("CREATE UNIQUE INDEX IF NOT EXISTS uq_wifi_survey_points_client_sample ON %s.wifi_survey_points(survey_id, client_sample_id) WHERE client_sample_id IS NOT NULL", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS missing_reason VARCHAR(40) NOT NULL DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS reporting_aps_count INTEGER", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS total_aps_count INTEGER", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS silent_aps JSONB NOT NULL DEFAULT '[]'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS probe_rtt_ms REAL", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS probe_jitter_ms REAL", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_survey_points ADD COLUMN IF NOT EXISTS probe_loss_pct REAL", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.site_configs ADD COLUMN IF NOT EXISTS survey_floorplan JSONB NOT NULL DEFAULT '{}'", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS location_lat DOUBLE PRECISION", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS location_lon DOUBLE PRECISION", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS location_note TEXT NOT NULL DEFAULT ''", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.devices ADD COLUMN IF NOT EXISTS location_updated_at TIMESTAMP WITH TIME ZONE", quotedSchema),
		fmt.Sprintf("ALTER TABLE %s.wifi_surveys ADD COLUMN IF NOT EXISTS ap_positions_snapshot JSONB NOT NULL DEFAULT '[]'", quotedSchema),
	}
	for _, m := range migrations {
		if _, err := DB.Exec(m); err != nil {
			return fmt.Errorf("tenant migration failed in %s: %w", safeSchema, err)
		}
	}

	// Seed API keys for sites without one
	seedTenantSiteAPIKeys(safeSchema)

	return nil
}

// ─── DATA MIGRATION ──────────────────────────────────────────────────────────

func runMigrationsForAllTenants() error {
	rows, err := DB.Query("SELECT schema_alias FROM tenants WHERE is_active = true")
	if err != nil {
		return fmt.Errorf("failed to query active tenants for migration: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			log.Printf("Warning: failed to scan tenant schema alias: %v", err)
			continue
		}
		schemaAlias, err := SafeTenantSchema(alias)
		if err != nil {
			log.Printf("Warning: invalid tenant alias %q: %v", alias, err)
			continue
		}
		log.Printf("[LANDLORD] Running migrations for tenant: %s", schemaAlias)
		if err := RunTenantMigrations(schemaAlias); err != nil {
			log.Printf("Error running migrations for tenant %s: %v", schemaAlias, err)
		}
	}
	return nil
}

func seedSuperAdminUser() error {
	var count int
	err := DB.QueryRow("SELECT COUNT(*) FROM users").Scan(&count)
	if err != nil {
		return err
	}

	if count == 0 {
		// Fresh install — create SUPERADMIN
		adminPass := os.Getenv("SUPERADMIN_DEFAULT_PASSWORD")
		if adminPass == "" {
			b := make([]byte, 12)
			rand.Read(b)
			adminPass = hex.EncodeToString(b)
		}

		hash, err := bcrypt.GenerateFromPassword([]byte(adminPass), bcrypt.DefaultCost)
		if err != nil {
			return fmt.Errorf("failed to hash bootstrap password: %w", err)
		}
		_, err = DB.Exec(
			"INSERT INTO users (username, password_hash, role) VALUES ($1, $2, 'SUPERADMIN')",
			"admin", string(hash),
		)
		if err != nil {
			return fmt.Errorf("failed to seed superadmin user: %w", err)
		}
		log.Println("=========================================================")
		log.Println("Bootstrap SUPERADMIN user created!")
		log.Println("Username: admin")
		log.Printf("Password: %s\n", adminPass)
		log.Println("Please change this password immediately after login.")
		log.Println("=========================================================")
	} else {
		// Upgrade existing admin to SUPERADMIN if no SUPERADMIN exists
		var saCount int
		DB.QueryRow("SELECT COUNT(*) FROM users WHERE role = 'SUPERADMIN'").Scan(&saCount)
		if saCount == 0 {
			_, err := DB.Exec("UPDATE users SET role = 'SUPERADMIN' WHERE username = 'admin' AND role = 'ADMIN'")
			if err != nil {
				log.Printf("Warning: failed to upgrade admin to SUPERADMIN: %v", err)
			} else {
				log.Println("[LANDLORD] Upgraded 'admin' user to SUPERADMIN role")
			}
		}
	}
	return nil
}

func seedTenantSiteAPIKeys(schema string) {
	safeSchema, err := SafeSchemaIdent(schema)
	if err != nil {
		log.Printf("[LANDLORD] refusing to seed API keys for invalid schema %q", schema)
		return
	}
	sitesTable := pgx.Identifier{safeSchema, "sites"}.Sanitize()
	rows, err := DB.Query(fmt.Sprintf("SELECT id, name FROM %s WHERE api_key IS NULL OR api_key = ''", sitesTable))
	if err != nil {
		return
	}
	defer rows.Close()

	var updates []struct{ id, name, key string }
	for rows.Next() {
		var id, name string
		if err := rows.Scan(&id, &name); err != nil {
			continue
		}
		b := make([]byte, 16)
		rand.Read(b)
		key := hex.EncodeToString(b)
		updates = append(updates, struct{ id, name, key string }{id, name, key})
	}

	for _, u := range updates {
		_, err := DB.Exec(fmt.Sprintf("UPDATE %s SET api_key = $1 WHERE id = $2", sitesTable), u.key, u.id)
		if err != nil {
			continue
		}
		fmt.Printf("SITIO [%s]: [%s] | API_KEY: [%s...]\n", safeSchema, u.name, maskAPIKey(u.key))
	}
}

// ─── TENANT CONTEXT HELPERS ──────────────────────────────────────────────────

// SetTenantSearchPath sets the search_path for the current connection to include
// the tenant schema first, then public. This allows unqualified queries to resolve
// to the tenant schema while still accessing public (landlord) tables.
func SetTenantSearchPath(tx *sql.Tx, schemaAlias string) error {
	fullSchema, err := SafeTenantSchema(schemaAlias)
	if err != nil {
		return fmt.Errorf("invalid schema alias: %s", schemaAlias)
	}
	var configuredPath string
	return tx.QueryRow("SELECT set_config('search_path', $1, true)", fullSchema+", public").Scan(&configuredPath)
}

// ─── VALIDATION ──────────────────────────────────────────────────────────────

// validSchemaRegex matches a *fully qualified* PostgreSQL identifier
// (i.e., it may already include the "tenant_" prefix). Identifiers are capped
// at 63 bytes per the SQL standard, so the prefix + alias must fit.
var validSchemaRegex = regexp.MustCompile(`^[a-zA-Z_][a-zA-Z0-9_]{0,62}$`)

// maskAPIKey returns the first 8 characters of an API key followed by an
// ellipsis. The full key is only ever printed once on bootstrap; operators
// who need to recover it can `SELECT api_key FROM sites WHERE id=...`.
func maskAPIKey(key string) string {
	if len(key) <= 8 {
		return "********"
	}
	return key[:8] + "..." + "(" + itoa(len(key)) + " chars)"
}

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	digits := ""
	neg := n < 0
	if neg {
		n = -n
	}
	for n > 0 {
		digits = string(rune('0'+n%10)) + digits
		n /= 10
	}
	if neg {
		return "-" + digits
	}
	return digits
}

func isValidSchemaName(name string) bool {
	return validSchemaRegex.MatchString(name)
}

// SafeTenantSchema validates a tenant alias and returns the fully qualified
// schema name ("tenant_<alias>"). The alias portion is capped so the resulting
// identifier fits within PostgreSQL's 63-byte identifier limit.
//
// This is the single entry point for composing "tenant_<x>" identifiers. All
// SQL building code that needs to interpolate a schema name MUST go through
// this helper (or SafeSchemaIdent) to prevent SQL injection via crafted
// tenant aliases.
func SafeTenantSchema(alias string) (string, error) {
	// 8 ("tenant_") + N alias <= 63 ⇒ N <= 55.
	const maxAliasLen = 55
	if alias == "" {
		return "", fmt.Errorf("empty tenant alias")
	}
	if len(alias) > maxAliasLen {
		return "", fmt.Errorf("tenant alias too long: %d > %d", len(alias), maxAliasLen)
	}
	if !validSchemaRegex.MatchString(alias) {
		return "", fmt.Errorf("invalid tenant alias %q", alias)
	}
	return "tenant_" + alias, nil
}

// SafeSchemaIdent validates a fully qualified schema name (e.g. "tenant_x"
// or "public"). Returns the input unchanged on success, error on failure.
func SafeSchemaIdent(schema string) (string, error) {
	if !isValidSchemaName(schema) {
		return "", fmt.Errorf("invalid schema identifier %q", schema)
	}
	return schema, nil
}

// SafeSQLSchemaIdent validates a schema and returns a PostgreSQL-quoted
// identifier suitable for the few DDL/query paths where a schema cannot be a
// query parameter. Callers must still keep all data values parameterized.
func SafeSQLSchemaIdent(schema string) (string, error) {
	safeSchema, err := SafeSchemaIdent(schema)
	if err != nil {
		return "", err
	}
	return pgx.Identifier{safeSchema}.Sanitize(), nil
}

// ─── LEGACY API COMPAT ──────────────────────────────────────────────────────
// These functions are used by existing handlers. They now operate via the
// search_path which defaults to the tenant schema set by middleware.

func UpsertDeviceState(schema string, deviceID string, stateJSON []byte, model string, lastIP string, agentVersion string) error {
	query := fmt.Sprintf(`
		INSERT INTO %s.devices (id, state_json, model, last_ip, agent_version, last_seen_at, updated_at) 
		VALUES ($1, $2, $3, $4, $5, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT (id) DO UPDATE SET 
			state_json = EXCLUDED.state_json,
			model = EXCLUDED.model,
			last_ip = EXCLUDED.last_ip,
			agent_version = EXCLUDED.agent_version,
			last_seen_at = CURRENT_TIMESTAMP,
			updated_at = CURRENT_TIMESTAMP
	`, schema)
	_, err := DB.Exec(query, deviceID, stateJSON, model, lastIP, agentVersion)
	return err
}

type LogEntry struct {
	Timestamp  string `json:"timestamp"`
	Level      string `json:"level"`
	Message    string `json:"message"`
	DeviceID   string `json:"device_id"`
	DeviceName string `json:"device_name"`
}

// MaxLogsPerTelemetry caps the number of log lines persisted from a single
// telemetry POST. Anything above is dropped. A runaway agent emitting 10k
// lines per cycle would otherwise monopolise the DB even with the new
// batch INSERT (the index still has to touch every row). 200 is a
// generous ceiling for the agent's `logread -l 20` × 10× retries.
const MaxLogsPerTelemetry = 200

// InsertDeviceLogs inserts a batch of log lines for one device in a single
// round-trip. Previously this was an N+1 loop: one prepared INSERT with a
// NOT EXISTS dedup subquery, executed once per log line. With 50 lines per
// telemetry × N devices × 6 cycles/min that meant 300+ full-table-scan
// INSERTs/min. Now it's one INSERT ... SELECT FROM unnest(...) with
// ON CONFLICT DO NOTHING, which is index-only and bounded by the batch size.
//
// The unique constraint on (device_id, log_timestamp, message) is the
// canonical dedup primitive — adding it as part of the migration was safe
// because the index created in the same migration lists the same columns.
func InsertDeviceLogs(schema string, deviceID string, logs []LogEntry) error {
	if len(logs) == 0 {
		return nil
	}
	// Defence in depth: even if the agent is misbehaving we don't want
	// one telemetry to write thousands of rows.
	if len(logs) > MaxLogsPerTelemetry {
		logs = logs[:MaxLogsPerTelemetry]
	}

	// Build parallel arrays for unnest.
	timestamps := make([]string, len(logs))
	severities := make([]string, len(logs))
	messages := make([]string, len(logs))
	for i, l := range logs {
		timestamps[i] = l.Timestamp
		severities[i] = l.Level
		messages[i] = l.Message
	}

	// ON CONFLICT DO NOTHING is the dedup primitive now: the unique
	// constraint (device_id, log_timestamp, message) catches duplicates
	// and skips them silently. The unnest pattern lets us send the whole
	// batch as a single round-trip with three array parameters.
	_, err := DB.Exec(fmt.Sprintf(`
		INSERT INTO %s.system_logs (device_id, log_timestamp, severity, message)
		SELECT $1, t.ts, t.sev, t.msg
		FROM unnest($2::timestamptz[], $3::text[], $4::text[]) AS t(ts, sev, msg)
		ON CONFLICT (device_id, log_timestamp, message) DO NOTHING
	`, schema), deviceID, timestamps, severities, messages)
	return err
}

// SweepOldLogs deletes system_logs rows older than the given number of
// days for one tenant schema. Returns the number of rows deleted. Called
// by a background cron in main.go so the table doesn't grow without bound.
func SweepOldLogs(ctx context.Context, schema string, olderThanDays int) (int64, error) {
	if olderThanDays <= 0 {
		olderThanDays = 7
	}
	// Postgres needs a string for the || ' days' concatenation. pgx
	// refuses to encode a bare int as text; strconv is the cheapest
	// conversion that satisfies the type checker.
	res, err := Tx(ctx).Exec(fmt.Sprintf(`
		DELETE FROM %s.system_logs
		 WHERE created_at < CURRENT_TIMESTAMP - ($1 || ' days')::interval
	`, schema), strconv.Itoa(olderThanDays))
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// SweepAllOldLogs runs SweepOldLogs against every active tenant schema.
// Tenant list is queried from the landlord registry; tenants added after
// the cron started are picked up on the next tick (15-minute cadence).
func SweepAllOldLogs(ctx context.Context, olderThanDays int) (map[string]int64, error) {
	rows, err := DB.QueryContext(ctx, `SELECT schema_alias FROM tenants WHERE is_active = true`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	out := make(map[string]int64)
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			continue
		}
		schema := "tenant_" + alias
		n, err := SweepOldLogs(ctx, schema, olderThanDays)
		if err != nil {
			log.Printf("[LOG_RETENTION] sweep %s failed: %v", schema, err)
			continue
		}
		if n > 0 {
			out[schema] = n
		}
	}
	return out, nil
}

// ─── UTILITY ─────────────────────────────────────────────────────────────────

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// GetTenantSchemaForSiteKey looks up which tenant schema contains a site with the given API key.
// This is used by the telemetry endpoint which authenticates via X-Site-Key.
func GetTenantSchemaForSiteKey(siteKey string) (string, error) {
	if strings.TrimSpace(siteKey) == "" {
		return "", fmt.Errorf("empty site key")
	}

	// Query all active tenant schemas
	rows, err := DB.Query("SELECT schema_alias FROM tenants WHERE is_active = true")
	if err != nil {
		return "", err
	}
	defer rows.Close()

	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			continue
		}
		schema, schemaErr := SafeTenantSchema(alias)
		if schemaErr != nil {
			continue
		}
		var count int
		sitesTable := pgx.Identifier{schema, "sites"}.Sanitize()
		err := DB.QueryRow(fmt.Sprintf("SELECT COUNT(*) FROM %s WHERE api_key = $1", sitesTable), siteKey).Scan(&count)
		if err == nil && count > 0 {
			return schema, nil
		}
	}

	return "", fmt.Errorf("site key not found in any tenant schema")
}

// GetTenantSchemaForDeviceToken resolves an enrolled device token to exactly
// one active tenant schema. Tokens are compared by the database as parameters;
// schema identifiers come only from the validated landlord registry.
func GetTenantSchemaForDeviceToken(deviceToken string) (string, error) {
	if strings.TrimSpace(deviceToken) == "" {
		return "", fmt.Errorf("empty device token")
	}
	rows, err := DB.Query("SELECT schema_alias FROM tenants WHERE is_active = true")
	if err != nil {
		return "", err
	}
	defer rows.Close()

	var match string
	for rows.Next() {
		var alias string
		if err := rows.Scan(&alias); err != nil {
			continue
		}
		schema, schemaErr := SafeTenantSchema(alias)
		if schemaErr != nil {
			continue
		}
		devicesTable := pgx.Identifier{schema, "devices"}.Sanitize()
		var found bool
		if err := DB.QueryRow(fmt.Sprintf("SELECT EXISTS (SELECT 1 FROM %s WHERE device_token = $1)", devicesTable), deviceToken).Scan(&found); err != nil {
			continue
		}
		if found {
			if match != "" {
				return "", fmt.Errorf("device token is ambiguous")
			}
			match = schema
		}
	}
	if match == "" {
		return "", fmt.Errorf("device token not found")
	}
	return match, nil
}

// Queryer is the subset of *sql.DB / *sql.Tx that we use across
// handlers. The Context variants are included so callers can bound
// query latency via r.Context() (regression: Jun 17 2026 — login
// handler hung indefinitely when the DB pool was exhausted because
// QueryRow had no per-request deadline).
type Queryer interface {
	Query(query string, args ...any) (*sql.Rows, error)
	QueryRow(query string, args ...any) *sql.Row
	Exec(query string, args ...any) (sql.Result, error)

	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

type txKeyType string

const TxKey = txKeyType("tx")

func Tx(ctx context.Context) Queryer {
	if tx, ok := ctx.Value(TxKey).(*sql.Tx); ok {
		return tx
	}
	return DB // Fallback to global connection pool if no transaction
}

// CommitRequestTx commits the transaction opened by WithAuth before a handler
// acknowledges a durable write. It is a no-op for handlers/tests without a
// request-scoped transaction; the auth middleware treats a second commit as
// sql.ErrTxDone and does not report it as a failure.
func CommitRequestTx(ctx context.Context) error {
	tx, ok := ctx.Value(TxKey).(*sql.Tx)
	if !ok {
		return nil
	}
	return tx.Commit()
}
