package documents

import (
	"testing"

	resourcesaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/access"
	documentsaccess "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/documents/access"
	"github.com/stretchr/testify/assert"
)

func TestNewlyGrantedDocumentUsers(t *testing.T) {
	t.Parallel()
	before := &documentsaccess.DocumentAccess{Users: []*resourcesaccess.UserAccess{
		{UserId: 1, Access: 2}, {UserId: 2, Access: 1},
	}}
	after := &documentsaccess.DocumentAccess{Users: []*resourcesaccess.UserAccess{
		{UserId: 1, Access: 3},
		{UserId: 2, Access: 2},
		{UserId: 2, Access: 2},
		{UserId: 3, Access: 2},
		{UserId: 4, Access: 1},
		{UserId: 5, Access: 2},
	}}
	assert.Equal(t, []int32{2, 3}, newlyGrantedDocumentUsers(before, after, 5))
	assert.Empty(t, newlyGrantedDocumentUsers(before, before, 5))
	assert.Equal(t, []int32{1}, newlyGrantedDocumentUsers(nil, before, 5))
}
