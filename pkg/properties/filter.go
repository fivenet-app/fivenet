package properties

import (
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	propertypb "github.com/fivenet-app/fivenet/v2026/gen/go/proto/resources/properties"
	"github.com/fivenet-app/fivenet/v2026/query/fivenet/table"
	"github.com/go-jet/jet/v2/mysql"
)

var ErrInvalidFilter = errors.New("invalid property filter")

type FilterConfig struct {
	Scope          propertypb.PropertyScope
	ScopeName      string
	ValuesTable    mysql.Table
	ParentMatch    mysql.BoolExpression
	PropertyKey    mysql.StringExpression
	ValueType      mysql.IntegerExpression
	ValueString    mysql.StringExpression
	ValueInteger   mysql.IntegerExpression
	ValueNumber    mysql.FloatExpression
	ValueBool      mysql.BoolExpression
	ValueTimestamp mysql.TimestampExpression
	ValueDate      mysql.DateExpression
}

// StringColumnFilterCondition compiles a logical property filter against a
// dedicated string column. The column expression is supplied by trusted store
// code; filter values remain parameterized.
func StringColumnFilterCondition(
	filter *propertypb.PropertyFilter,
	column string,
) (mysql.BoolExpression, error) {
	if filter == nil || filter.GetValue() == nil {
		return nil, ErrInvalidFilter
	}
	if _, ok := filter.GetValue().GetValue().(*propertypb.PropertyValue_StringValue); !ok {
		return nil, ErrInvalidFilter
	}

	var operator string
	value := any(filter.GetValue().GetStringValue())
	var escape string
	switch filter.GetOperation() {
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_EQUALS:
		operator = "="
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_NOT_EQUALS:
		operator = "<>"
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_GREATER_THAN:
		operator = ">"
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_GREATER_THAN_OR_EQUAL:
		operator = ">="
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_LESS_THAN:
		operator = "<"
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_LESS_THAN_OR_EQUAL:
		operator = "<="
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_CONTAINS:
		operator = "LIKE"
		escape = " ESCAPE '\\\\'"
		value = "%" + strings.ReplaceAll(
			strings.ReplaceAll(filter.GetValue().GetStringValue(), "%", "\\%"),
			"_",
			"\\_",
		) + "%"
	default:
		return nil, ErrInvalidFilter
	}

	return mysql.RawBool(
		column+" "+operator+" $value"+escape,
		mysql.RawArgs{"$value": value},
	), nil
}

// FilterCondition compiles a definition-aware correlated EXISTS condition for
// a scalar property value table. System definitions come from the registry;
// custom definitions are checked in the database. System overrides only need
// a disabled-row check because generated system definitions default enabled.
func FilterCondition(
	filter *propertypb.PropertyFilter,
	config FilterConfig,
) (mysql.BoolExpression, error) {
	valueType, _, value, err := filterValue(filter.GetValue())
	if err != nil ||
		filter.GetOperation() == propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_UNSPECIFIED {
		return nil, ErrInvalidFilter
	}
	var operator string
	var escape string
	switch filter.GetOperation() {
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_EQUALS:
		operator = "="
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_NOT_EQUALS:
		operator = "<>"
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_GREATER_THAN:
		operator = ">"
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_GREATER_THAN_OR_EQUAL:
		operator = ">="
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_LESS_THAN:
		operator = "<"
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_LESS_THAN_OR_EQUAL:
		operator = "<="
	case propertypb.PropertyFilterOperation_PROPERTY_FILTER_OPERATION_CONTAINS:
		if valueType != propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_STRING {
			return nil, ErrInvalidFilter
		}
		operator, escape = "LIKE", " ESCAPE '!'"
		value = "%" + strings.NewReplacer("!", "!!", "%", "!%", "_", "!_").Replace(fmt.Sprint(value)) + "%"
	default:
		return nil, ErrInvalidFilter
	}

	tDefinitions := table.FivenetPropertyDefinitions
	var definitionCheck mysql.BoolExpression = mysql.EXISTS(
		mysql.SELECT(mysql.Int(1)).FROM(tDefinitions).WHERE(
			tDefinitions.Scope.EQ(mysql.String(config.ScopeName)).
				AND(tDefinitions.PropertyKey.EQ(mysql.String(filter.GetKey()))).
				AND(tDefinitions.DeletedAt.IS_NULL()).
				AND(tDefinitions.Enabled.IS_TRUE()).
				AND(tDefinitions.Searchable.IS_TRUE()),
		),
	)
	if definition, ok := SystemPropertyDefinition(config.Scope, filter.GetKey()); ok {
		if !definition.GetSearchable() || definition.GetValueType() != valueType {
			return nil, ErrInvalidFilter
		}
		tOverrides := table.FivenetPropertySystemOverrides
		definitionCheck = mysql.NOT(mysql.EXISTS(
			mysql.SELECT(mysql.Int(1)).FROM(tOverrides).WHERE(
				tOverrides.Scope.EQ(mysql.String(config.ScopeName)).
					AND(tOverrides.PropertyKey.EQ(mysql.String(filter.GetKey()))).
					AND(tOverrides.Enabled.IS_FALSE()),
			),
		))
	}
	var column, literal mysql.Expression
	switch valueType {
	case propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_STRING:
		column, literal = config.ValueString, mysql.String(value.(string))
	case propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_INTEGER:
		column, literal = config.ValueInteger, mysql.Int(value.(int64))
	case propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_NUMBER:
		column, literal = config.ValueNumber, mysql.Float(value.(float64))
	case propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_BOOL:
		column, literal = config.ValueBool, mysql.Bool(value.(bool))
	case propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_TIMESTAMP:
		column, literal = config.ValueTimestamp, mysql.TimestampT(value.(time.Time))
	case propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_DATE:
		column, literal = config.ValueDate, mysql.DateT(value.(time.Time))
	default:
		return nil, ErrInvalidFilter
	}
	comparison := mysql.BoolExp(mysql.CustomExpression(column, mysql.Token(" "+operator+" "), literal, mysql.Token(escape)))
	return mysql.EXISTS(
		mysql.SELECT(mysql.Int(1)).FROM(config.ValuesTable).WHERE(
			config.ParentMatch.AND(config.PropertyKey.EQ(mysql.String(filter.GetKey()))).
				AND(config.ValueType.EQ(mysql.Int(int64(valueType)))).AND(comparison),
		),
	).AND(definitionCheck), nil
}

func filterValue(
	value *propertypb.PropertyValue,
) (propertypb.PropertyValueType, string, any, error) {
	if value == nil {
		return 0, "", nil, ErrInvalidFilter
	}
	switch v := value.GetValue().(type) {
	case *propertypb.PropertyValue_StringValue:
		return propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_STRING, "value_string", v.StringValue, nil
	case *propertypb.PropertyValue_IntegerValue:
		return propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_INTEGER, "value_integer", v.IntegerValue, nil
	case *propertypb.PropertyValue_NumberValue:
		if math.IsNaN(v.NumberValue) || math.IsInf(v.NumberValue, 0) {
			return 0, "", nil, ErrInvalidFilter
		}
		return propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_NUMBER, "value_number", v.NumberValue, nil
	case *propertypb.PropertyValue_BoolValue:
		return propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_BOOL, "value_bool", v.BoolValue, nil
	case *propertypb.PropertyValue_TimestampValue:
		if v.TimestampValue == nil || v.TimestampValue.GetTimestamp() == nil {
			return 0, "", nil, ErrInvalidFilter
		}
		return propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_TIMESTAMP, "value_timestamp", v.TimestampValue.AsTime(), nil
	case *propertypb.PropertyValue_DateValue:
		date, err := LocalDateToTime(v.DateValue)
		if err != nil {
			return 0, "", nil, ErrInvalidFilter
		}
		return propertypb.PropertyValueType_PROPERTY_VALUE_TYPE_DATE, "value_date", date, nil
	default:
		return 0, "", nil, ErrInvalidFilter
	}
}
