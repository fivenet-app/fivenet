package audit

import (
	"errors"
	"strings"
	"testing"
	"unicode/utf8"

	auditpb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/audit"
	"github.com/stretchr/testify/require"
	"go.uber.org/zap"
	"go.uber.org/zap/zaptest/observer"
)

func TestLogStoreFailureIdentifiesEntryWithoutMetadataValues(t *testing.T) {
	t.Parallel()

	core, observed := observer.New(zap.ErrorLevel)
	store := &AuditStorer{logger: zap.New(core)}
	meta := &auditpb.AuditEntryMeta{Meta: map[string]string{"path": "private/雪\".png"}}
	entry := &auditpb.AuditEntry{
		Service: "documents.DocumentsService",
		Method:  "UploadFile",
		Meta:    meta,
	}
	store.logStoreFailure(entry, errors.New("database failure"))

	logs := observed.All()
	require.Len(t, logs, 1)
	fields := logs[0].ContextMap()
	require.Equal(t, "documents.DocumentsService", fields["service"])
	require.Equal(t, "UploadFile", fields["method"])
	require.Equal(t, "database failure", fields["error"])
	serialized, err := meta.Value()
	require.NoError(t, err)
	// Protobuf JSON may vary whitespace between serializations.
	require.InDelta(
		t,
		utf8.RuneCountInString(serialized.(string)),
		fields["meta_json_chars_approx"],
		4,
	)
	require.NotContains(t, strings.TrimSpace(logs[0].Message), "private")
	for _, value := range fields {
		if text, ok := value.(string); ok {
			require.NotContains(t, text, "private")
		}
	}
}
