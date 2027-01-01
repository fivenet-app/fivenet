package properties

import (
	"math"
	"testing"
	"time"

	propertypb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/properties"
	"github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/timestamp"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestFilterConditionValueTypes(t *testing.T) {
	t.Parallel()

	values := table.FivenetUserPropertyValues.AS("property_filter_2")
	user := table.FivenetUser.AS("user")
	config := FilterConfig{
		Scope:       propertypb.PropertyScope_PROPERTY_SCOPE_USER,
		ScopeName:   "user",
		ValuesTable: values.Table,
		ParentMatch: values.UserID.EQ(
			user.ID,
		),
		PropertyKey:    values.PropertyKey,
		ValueType:      values.ValueType,
		ValueString:    values.ValueString,
		ValueInteger:   values.ValueInteger,
		ValueNumber:    values.ValueNumber,
		ValueBool:      values.ValueBool,
		ValueTimestamp: values.ValueTimestamp,
		ValueDate:      values.ValueDate,
	}
	date := &propertypb.LocalDate{}
	date.SetYear(2025)
	date.SetMonth(4)
	date.SetDay(7)
	instant := time.Date(2025, 4, 7, 12, 30, 0, 0, time.UTC)
	tests := []struct {
		name, column string
		set          func(*propertypb.PropertyValue)
		arg          any
	}{
		{
			"string",
			"value_string",
			func(v *propertypb.PropertyValue) { v.SetStringValue("hello") },
			"hello",
		},
		{
			"integer",
			"value_integer",
			func(v *propertypb.PropertyValue) { v.SetIntegerValue(42) },
			int64(42),
		},
		{
			"number",
			"value_number",
			func(v *propertypb.PropertyValue) { v.SetNumberValue(2.5) },
			2.5,
		},
		{"bool", "value_bool", func(v *propertypb.PropertyValue) { v.SetBoolValue(true) }, true},
		{
			"timestamp",
			"value_timestamp",
			func(v *propertypb.PropertyValue) { v.SetTimestampValue(timestamp.New(instant)) },
			instant,
		},
		{
			"date",
			"value_date",
			func(v *propertypb.PropertyValue) { v.SetDateValue(date) },
			time.Date(2025, 4, 7, 0, 0, 0, 0, time.UTC),
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			value := &propertypb.PropertyValue{}
			tt.set(value)
			condition, err := FilterCondition(
				&propertypb.PropertyFilter{
					Key:       "user.custom",
					Operation: propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_EQUALS,
					Value:     value,
				},
				config,
			)
			require.NoError(t, err)
			sql, args := user.SELECT(user.ID).FROM(user).WHERE(condition).Sql()
			assert.Contains(t, sql, "property_filter_2."+tt.column+" = ")
			assert.Contains(t, args, tt.arg)
		})
	}
	invalid := &propertypb.PropertyValue{}
	invalid.SetNumberValue(math.NaN())
	_, err := FilterCondition(
		&propertypb.PropertyFilter{
			Key:       "user.custom",
			Operation: propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_EQUALS,
			Value:     invalid,
		},
		config,
	)
	assert.ErrorIs(t, err, ErrInvalidFilter)
}
