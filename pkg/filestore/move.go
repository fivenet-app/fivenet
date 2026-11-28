package filestore

import (
	"context"
	"database/sql"
	"errors"
	"fmt"

	"github.com/fivenet-app/fivenet/v2026/pkg/storage"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
	"github.com/go-jet/jet/v2/qrm"
)

var (
	// ErrMoveDestinationExists prevents a move from replacing another file's
	// database identity. Callers must decide how to resolve a path collision.
	ErrMoveDestinationExists = errors.New("filestore move destination already exists")
	// ErrMoveSourceChanged indicates that the file no longer has the path the
	// caller planned to move. This protects against moving stale metadata.
	ErrMoveSourceChanged = errors.New("filestore move source changed")
)

// Move is a storage relocation whose database update participates in a caller
// supplied transaction. It first copies the source object to destination and
// then changes fivenet_files.file_path for fileID. The returned move must be
// finalized after the transaction commits, or rolled back if it does not.
//
// Storage systems cannot participate in the SQL transaction. Copying first
// keeps the database URL usable as soon as the transaction commits; callers
// then remove the old object with Finalize. Rollback removes the copied object
// while retaining the original source object.
type Move struct {
	store       storage.IStorage
	source      string
	destination string
}

// MoveFileInTx copies source to destination and updates the matching file row
// in tx. source must be the file's current path and destination must not
// already belong to another fivenet_files row.
func MoveFileInTx(
	ctx context.Context,
	tx *sql.Tx,
	store storage.IStorage,
	fileID int64,
	source, destination string,
) (*Move, error) {
	if source == destination {
		return &Move{}, nil
	}

	tFiles := table.FivenetFiles
	file := struct {
		Path string `alias:"file_path"`
	}{}
	if err := tFiles.
		SELECT(tFiles.FilePath.AS("file_path")).
		FROM(tFiles).
		WHERE(tFiles.ID.EQ(mysql.Int64(fileID))).
		FOR(mysql.UPDATE()).
		QueryContext(ctx, tx, &file); err != nil {
		return nil, err
	}
	if file.Path != source {
		return nil, fmt.Errorf(
			"%w: file id %d has path %q, expected %q",
			ErrMoveSourceChanged,
			fileID,
			file.Path,
			source,
		)
	}

	var destinationFile struct {
		ID int64 `alias:"id"`
	}
	err := tFiles.
		SELECT(tFiles.ID.AS("id")).
		FROM(tFiles).
		WHERE(tFiles.FilePath.EQ(mysql.String(destination))).
		LIMIT(1).
		FOR(mysql.UPDATE()).
		QueryContext(ctx, tx, &destinationFile)
	if err == nil {
		return nil, fmt.Errorf(
			"%w: %q belongs to file id %d",
			ErrMoveDestinationExists,
			destination,
			destinationFile.ID,
		)
	}
	if !errors.Is(err, qrm.ErrNoRows) {
		return nil, err
	}

	object, info, err := store.Get(ctx, source)
	if err != nil {
		return nil, err
	}
	if object == nil || info == nil {
		return nil, fmt.Errorf("get move source %q: %w", source, storage.ErrNotFound)
	}
	defer func() {
		_ = object.Close()
	}()

	if _, err := store.Put(
		ctx,
		destination,
		object,
		info.GetSize(),
		info.GetContentType(),
	); err != nil {
		if cleanupErr := store.Delete(ctx, destination); cleanupErr != nil {
			return nil, errors.Join(err, cleanupErr)
		}
		return nil, err
	}

	move := &Move{
		store:       store,
		source:      source,
		destination: destination,
	}
	result, err := tFiles.
		UPDATE(tFiles.FilePath).
		SET(mysql.String(destination)).
		WHERE(mysql.AND(
			tFiles.ID.EQ(mysql.Int64(fileID)),
			tFiles.FilePath.EQ(mysql.String(source)),
		)).
		LIMIT(1).
		ExecContext(ctx, tx)
	if err != nil {
		_ = move.Rollback(ctx)
		return nil, err
	}
	rows, err := result.RowsAffected()
	if err != nil {
		_ = move.Rollback(ctx)
		return nil, err
	}
	if rows != 1 {
		_ = move.Rollback(ctx)
		return nil, fmt.Errorf("%w: file id %d was not updated", ErrMoveSourceChanged, fileID)
	}

	return move, nil
}

// MoveFileInTx relocates a file managed by this handler. It is the preferred
// form for handler users because it keeps storage access inside filestore.
func (h *Handler[P]) MoveFileInTx(
	ctx context.Context,
	tx *sql.Tx,
	fileID int64,
	source, destination string,
) (*Move, error) {
	return MoveFileInTx(ctx, tx, h.store, fileID, source, destination)
}

// Finalize removes the source object after the surrounding transaction has
// committed. It is safe to retry when deletion fails.
func (m *Move) Finalize(ctx context.Context) error {
	if m == nil || m.source == "" {
		return nil
	}
	return m.store.Delete(ctx, m.source)
}

// Rollback removes the copied destination object after the surrounding SQL
// transaction did not commit. The original source is deliberately retained.
func (m *Move) Rollback(ctx context.Context) error {
	if m == nil || m.destination == "" {
		return nil
	}
	return m.store.Delete(ctx, m.destination)
}
