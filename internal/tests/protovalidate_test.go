package tests

import (
	"strings"
	"testing"

	"buf.build/go/protovalidate"
	commontests "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/common/tests"
	"github.com/stretchr/testify/require"
)

func TestGeneratedResourceValidationRules(t *testing.T) {
	t.Parallel()
	require.NoError(
		t,
		protovalidate.Validate(&commontests.SimpleObject{Field1: strings.Repeat("a", 40)}),
	)
	require.Error(
		t,
		protovalidate.Validate(&commontests.SimpleObject{Field1: strings.Repeat("a", 41)}),
	)
	require.Error(
		t,
		protovalidate.Validate(&commontests.SimpleObject{Field1: strings.Repeat("a", 41)}),
	)
}
