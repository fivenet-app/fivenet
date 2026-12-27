package documentsstore

import (
	"regexp"
	"testing"

	"github.com/DATA-DOG/go-sqlmock"
	documentstemplates "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/documents/templates"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/userinfo"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreListTemplates(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
	})

	store := New(testParams(db))

	mock.ExpectQuery(regexp.QuoteMeta(`SELECT template_short.id AS "template_short.id"`) +
		`(?s).*` + regexp.QuoteMeta(`FROM fivenet_documents_templates AS template_short LEFT JOIN fivenet_documents_categories AS category ON (category.id = template_short.category_id)`) +
		`(?s).*` + regexp.QuoteMeta(`WHERE template_short.creator_job = ? ORDER BY template_short.sort_rank ASC, template_short.id ASC;`)).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	templates, err := store.ListTemplates(t.Context(), false, &userinfo.UserInfo{Superuser: true})
	require.NoError(t, err)
	assert.Empty(t, templates)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStoreListTemplatesUsesAclBranchesForNonSuperuser(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
	})

	store := New(testParams(db))

	mock.ExpectQuery(`(?s).*fivenet_documents_templates_access.*` +
		regexp.QuoteMeta(`SELECT template_short.id AS "template_short.id"`) +
		`.*ORDER BY template_short.sort_rank ASC, template_short.id ASC;`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	templates, err := store.ListTemplates(
		t.Context(),
		false,
		&userinfo.UserInfo{
			UserId:   3,
			Job:      "doj",
			JobGrade: 16,
		},
	)
	require.NoError(t, err)
	assert.Empty(t, templates)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStoreGetTemplate(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
	})

	store := New(testParams(db))

	mock.ExpectQuery(`(?s).*FROM fivenet_documents_templates AS template.*LIMIT \?.*`).
		WillReturnRows(sqlmock.NewRows([]string{"id"}))

	tmpl, err := store.GetTemplate(t.Context(), 42, false)
	require.NoError(t, err)
	assert.Nil(t, tmpl)
	require.NoError(t, mock.ExpectationsWereMet())
}

func TestStoreTemplateWrites(t *testing.T) {
	t.Parallel()

	db, mock, err := sqlmock.New()
	require.NoError(t, err)
	t.Cleanup(func() {
		_ = db.Close()
	})

	store := New(testParams(db))
	tmpl := &documentstemplates.Template{Id: 7, Title: "Hello"}

	mock.ExpectExec(regexp.QuoteMeta(`INSERT INTO fivenet_documents_templates`)).
		WillReturnResult(sqlmock.NewResult(7, 1))
	_, err = store.CreateTemplate(t.Context(), db, tmpl, "doj", nil, "000000001000")
	require.NoError(t, err)

	mock.ExpectExec(regexp.QuoteMeta(`UPDATE fivenet_documents_templates SET`)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, store.UpdateTemplate(t.Context(), db, tmpl, nil))

	mock.ExpectExec(regexp.QuoteMeta(`UPDATE fivenet_documents_templates SET`)).
		WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(t, store.DeleteTemplate(t.Context(), db, 7, "doj", nil))

	require.NoError(t, mock.ExpectationsWereMet())
}

func TestUpdateTemplatePreservesOmittedContentAccess(t *testing.T) {
	t.Parallel()

	var query string
	db, mock, err := sqlmock.New(
		sqlmock.QueryMatcherOption(sqlmock.QueryMatcherFunc(func(_, actual string) error {
			query = actual
			return nil
		})),
	)
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	mock.ExpectExec("UPDATE").WillReturnResult(sqlmock.NewResult(0, 1))
	require.NoError(
		t,
		New(
			testParams(db),
		).UpdateTemplate(t.Context(), db, &documentstemplates.Template{Id: 7}, nil),
	)
	require.Regexp(t, `(?i)\baccess\s*=\s*(?:[\w]+\.)?access\b`, query)
	require.NoError(t, mock.ExpectationsWereMet())
}
