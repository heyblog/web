package databasebackup

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"heyblog-api/internal/domain/site"

	"github.com/google/uuid"

	"github.com/jackc/pgx/v5"
)

func (service *Service) Inspect(ctx context.Context, file *os.File, actor string) (Inspection, error) {
	preview, _, err := service.inspect(ctx, file, actor)
	return preview, err
}

func (service *Service) inspect(ctx context.Context, file *os.File, actor string) (previewResult Inspection, documentResult document, resultErr error) {
	defer func() {
		if ctx.Err() != nil {
			resultErr = ctx.Err()
		}
	}()
	reader := contextReader{ctx, file}
	info, err := file.Stat()
	if err != nil {
		return Inspection{}, document{}, err
	}
	if info.Size() > FileLimit {
		return Inspection{}, document{}, ErrTooLarge
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return Inspection{}, document{}, err
	}
	hash := sha256.New()
	decoder := json.NewDecoder(io.TeeReader(reader, hash))
	decoder.UseNumber()
	if err = scanJSON(decoder, 0); err != nil {
		return Inspection{}, document{}, err
	}
	if err = requireEOF(decoder); err != nil {
		return Inspection{}, document{}, err
	}
	checksum := hex.EncodeToString(hash.Sum(nil))
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return Inspection{}, document{}, err
	}
	tx, err := service.pool.BeginTx(ctx, pgx.TxOptions{IsoLevel: pgx.RepeatableRead, AccessMode: pgx.ReadOnly})
	if err != nil {
		return Inspection{}, document{}, err
	}
	defer rollback(ctx, tx)
	inventory, err := columns(ctx, tx)
	if err != nil {
		return Inspection{}, document{}, err
	}
	doc, err := readDocument(reader, nil)
	if err != nil {
		return Inspection{}, document{}, err
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return Inspection{}, document{}, err
	}
	source, err := backupSourceInventory(ctx, tx, doc.header.SchemaVersion, inventory)
	if err != nil {
		return Inspection{}, document{}, err
	}
	doc.retiredOnly = make(map[string]bool)
	if _, err = readDocument(reader, func(name string, row json.RawMessage) error {
		if err := validateRow(name, row, source); err != nil {
			return err
		}
		if name == "identity.api_client_scopes" {
			var grant archivedGrant
			if err := json.Unmarshal(row, &grant); err != nil {
				return ErrInvalid
			}
			only, seen := doc.retiredOnly[grant.ClientID]
			doc.retiredOnly[grant.ClientID] = (!seen || only) && grant.Scope == retiredScope
		}
		return nil
	}); err != nil {
		return Inspection{}, document{}, err
	}
	if err = doc.prepareConversion(ctx, file); err != nil {
		return Inspection{}, document{}, err
	}
	convertedInventory := inventory
	if doc.header.SchemaVersion < registrySchemaVersion {
		legacy, inventoryErr := readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema14_columns()")
		if inventoryErr != nil {
			return Inspection{}, document{}, inventoryErr
		}
		convertedInventory = make(columnInventory, len(inventory)+1)
		for name, fields := range inventory {
			convertedInventory[name] = fields
		}
		convertedInventory["directory.sites"] = legacy["directory.sites"]
	}
	if _, err = file.Seek(0, io.SeekStart); err != nil {
		return Inspection{}, document{}, err
	}
	identities, err := readTargetAdmins(ctx, tx, actor)
	if err != nil {
		return Inspection{}, document{}, err
	}
	_, err = readDocument(reader, func(name string, row json.RawMessage) error {
		if err := identities.check(doc.header, name, row); err != nil {
			return err
		}
		converted, conversionErr := doc.convertRow(name, row)
		if conversionErr != nil {
			return conversionErr
		}
		if converted == nil {
			return nil
		}
		return validateRow(doc.restoreDataset(name), converted, convertedInventory)
	})
	if err != nil {
		return Inspection{}, document{}, err
	}
	preview := doc.inspection(checksum, actor)
	preview.Issues, err = targetIssues(ctx, tx, actor)
	if err != nil {
		return Inspection{}, document{}, err
	}
	preview.TargetReady = len(preview.Issues) == 0
	if err = identities.complete(ctx, tx, &preview); err != nil {
		return Inspection{}, document{}, err
	}
	return preview, doc, tx.Commit(ctx)
}

func validateRow(name string, raw json.RawMessage, inventory columnInventory) error {
	var row map[string]json.RawMessage
	if err := json.Unmarshal(raw, &row); err != nil {
		return ErrInvalid
	}
	fields := inventory[name]
	if strings.HasPrefix(name, "graph.") {
		if name == "graph.vertices" {
			fields = map[string]string{"normalized_host": "text", "site_id": "uuid"}
		} else {
			fields = map[string]string{"source_host": "text", "target_host": "text", "target_url": "text", "status": "text", "created_at_ms": "bigint", "updated_at_ms": "bigint"}
		}
	}
	if len(row) != len(fields) {
		return ErrInvalid
	}
	for field, rawValue := range row {
		typeName, ok := fields[field]
		if !ok {
			return ErrInvalid
		}
		if name == "directory.sites" || name == "site_registry.sites" || name == "blog.blogs" {
			if err := validateSiteAnnotationField(field, rawValue); err != nil {
				return err
			}
		}
		if bytes.Equal(rawValue, []byte("null")) {
			continue
		}
		switch typeName {
		case "bigint", "bytea", "text", "character varying", "uuid", "timestamp with time zone":
			var value string
			if err := json.Unmarshal(rawValue, &value); err != nil {
				return ErrInvalid
			}
			var err error
			switch typeName {
			case "bigint":
				_, err = strconv.ParseInt(value, 10, 64)
			case "bytea":
				_, err = base64.StdEncoding.DecodeString(value)
			case "uuid":
				_, err = uuid.Parse(value)
			case "timestamp with time zone":
				_, err = time.Parse(time.RFC3339Nano, value)
			}
			if err != nil {
				return ErrInvalid
			}
		case "boolean":
			var value bool
			if err := json.Unmarshal(rawValue, &value); err != nil {
				return ErrInvalid
			}
		case "integer", "smallint":
			bits := 32
			if typeName == "smallint" {
				bits = 16
			}
			if _, err := strconv.ParseInt(string(rawValue), 10, bits); err != nil {
				return ErrInvalid
			}
		case "numeric":
			decoder := json.NewDecoder(bytes.NewReader(rawValue))
			decoder.UseNumber()
			token, err := decoder.Token()
			if _, ok := token.(json.Number); err != nil || !ok {
				return ErrInvalid
			}
		}
	}
	return nil
}

func backupSourceInventory(ctx context.Context, tx pgx.Tx, version int, live columnInventory) (columnInventory, error) {
	switch version {
	case schemaVersion:
		return live, nil
	case registrySchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema15_columns()")
	case urlClassificationSchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema14_columns()")
	case removalCycleSchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema13_columns()")
	case ledgerSchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema12_columns()")
	case aiOperatedSchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema11_columns()")
	case annotationStagesSchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema10_columns()")
	case monitoringSchemaVersion:
		return readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema9_columns()")
	default:
		frozen, err := readColumns(ctx, tx, "SELECT dataset,column_name,type_name FROM directory.backup_schema8_columns()")
		if err != nil {
			return nil, err
		}
		return sourceInventory(frozen, version), nil
	}
}

func validateSiteAnnotationField(field string, value json.RawMessage) error {
	switch field {
	case "blog_status":
		var status site.BlogStatus
		if json.Unmarshal(value, &status) != nil || !status.IsValid() {
			return ErrInvalid
		}
	case "url_invalid", "basic_annotated", "friends_annotated", "is_ai_operated":
		if string(value) != "true" && string(value) != "false" {
			return ErrInvalid
		}
	case "non_blog_reference":
		if string(value) == "null" {
			return nil
		}
		var reference struct {
			CapturedAt time.Time                  `json:"captured_at"`
			Site       map[string]json.RawMessage `json:"site"`
			Outgoing   []json.RawMessage          `json:"outgoing"`
			Incoming   []json.RawMessage          `json:"incoming"`
			Reviewed   *bool                      `json:"friends_reviewed"`
		}
		if json.Unmarshal(value, &reference) != nil || reference.CapturedAt.IsZero() ||
			reference.Site == nil || reference.Outgoing == nil || reference.Incoming == nil || reference.Reviewed == nil {
			return ErrInvalid
		}
	}
	return nil
}
