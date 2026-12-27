// Copyright HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package tfcompat

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/zclconf/go-cty/cty/convert"

	"github.com/zclconf/go-cty/cty"
)

// FlatmapValueFromHCL2 converts a value from HCL2 (really, from the cty dynamic
// types library that HCL2 uses) to a map compatible with what would be
// produced by the "flatmap" package.
//
// The type of the given value informs the structure of the resulting map.
// The value must be of an object type or this function will panic.
//
// Flatmap values can only represent maps when they are of primitive types,
// so the given value must not have any maps of complex types or the result
// is undefined.
func FlatmapValueFromHCL2(v cty.Value) map[string]string {
	if v.IsNull() {
		return nil
	}

	if !v.Type().IsObjectType() {
		panic(fmt.Sprintf("HCL2ValueFromFlatmap called on %#v", v.Type()))
	}

	m := make(map[string]string)
	flatmapValueFromHCL2Map(m, "", v)
	return m
}

func flatmapValueFromHCL2Value(m map[string]string, key string, val cty.Value) {
	ty := val.Type()
	switch {
	case ty.IsPrimitiveType() || ty == cty.DynamicPseudoType:
		flatmapValueFromHCL2Primitive(m, key, val)
	case ty.IsObjectType() || ty.IsMapType():
		flatmapValueFromHCL2Map(m, key+".", val)
	case ty.IsTupleType() || ty.IsListType() || ty.IsSetType():
		flatmapValueFromHCL2Seq(m, key+".", val)
	default:
		panic(fmt.Sprintf("cannot encode %s to flatmap", ty.FriendlyName()))
	}
}

func flatmapValueFromHCL2Primitive(m map[string]string, key string, val cty.Value) {
	if !val.IsKnown() {
		m[key] = UnknownVariableValue
		return
	}
	if val.IsNull() {
		// Omit entirely
		return
	}

	var err error
	val, err = convert.Convert(val, cty.String)
	if err != nil {
		// Should not be possible, since all primitive types can convert to string.
		panic(fmt.Sprintf("invalid primitive encoding to flatmap: %s", err))
	}
	m[key] = val.AsString()
}

func flatmapValueFromHCL2Map(m map[string]string, prefix string, val cty.Value) {
	if val.IsNull() {
		// Omit entirely
		return
	}
	if !val.IsKnown() {
		switch {
		case val.Type().IsObjectType():
			// Whole objects can't be unknown in flatmap, so instead we'll
			// just write all of the attribute values out as unknown.
			for name, aty := range val.Type().AttributeTypes() {
				flatmapValueFromHCL2Value(m, prefix+name, cty.UnknownVal(aty))
			}
		default:
			m[prefix+"%"] = UnknownVariableValue
		}
		return
	}

	itemCount := 0
	for it := val.ElementIterator(); it.Next(); {
		ak, av := it.Element()
		name := ak.AsString()
		flatmapValueFromHCL2Value(m, prefix+name, av)
		itemCount++
	}
	if !val.Type().IsObjectType() { // objects don't have an explicit count included, since their attribute count is fixed
		m[prefix+"%"] = strconv.Itoa(itemCount)
	}
}

func flatmapValueFromHCL2Seq(m map[string]string, prefix string, val cty.Value) {
	if val.IsNull() {
		// Omit entirely
		return
	}
	if !val.IsKnown() {
		m[prefix+"#"] = UnknownVariableValue
		return
	}

	// For sets this won't actually generate exactly what helper/schema would've
	// generated, because we don't have access to the set key function it
	// would've used. However, in practice it doesn't actually matter what the
	// keys are as long as they are unique, so we'll just generate sequential
	// indexes for them as if it were a list.
	//
	// An important implication of this, however, is that the set ordering will
	// not be consistent across mutations and so different keys may be assigned
	// to the same value when round-tripping. Since this shim is intended to
	// be short-lived and not used for round-tripping, we accept this.
	i := 0
	for it := val.ElementIterator(); it.Next(); {
		_, av := it.Element()
		key := prefix + strconv.Itoa(i)
		flatmapValueFromHCL2Value(m, key, av)
		i++
	}
	m[prefix+"#"] = strconv.Itoa(i)
}

// HCL2ValueFromFlatmap converts a map compatible with what would be produced
// by the "flatmap" package to a HCL2 (really, the cty dynamic types library
// that HCL2 uses) object type.
//
// The intended result type must be provided in order to guide how the
// map contents are decoded. This must be an object type or this function
// will panic.
//
// Flatmap values can only represent maps when they are of primitive types,
// so the given type must not have any maps of complex types or the result
// is undefined.
//
// The result may contain null values if the given map does not contain keys
// for all of the different key paths implied by the given type.
func HCL2ValueFromFlatmap(m map[string]string, ty cty.Type) (cty.Value, error) {
	if m == nil {
		return cty.NullVal(ty), nil
	}
	if !ty.IsObjectType() {
		panic(fmt.Sprintf("HCL2ValueFromFlatmap called on %#v", ty))
	}

	return hcl2ValueFromFlatmapObject(m, "", concreteType(ty).AttributeTypes(), "")
}

// Optional attributes constrain configuration, not state. A block that one list
// element lacks would otherwise have a different type than in the next element,
// which cty refuses with a panic.
func concreteType(ty cty.Type) cty.Type { return ty.WithoutOptionalAttributesDeep() }

func hcl2ValueFromFlatmapValue(m map[string]string, key string, ty cty.Type) (cty.Value, error) {
	var val cty.Value
	var err error
	switch {
	case ty.IsPrimitiveType():
		raw, exists := m[key]
		if !exists {
			return cty.NullVal(ty), nil
		}
		val, err = hcl2ValueFromFlatmapPrimitive(raw, key, ty)
	case ty.IsObjectType():
		val, err = hcl2ValueFromFlatmapObject(m, key+".", ty.AttributeTypes(), "")
	case ty.IsTupleType():
		val, err = hcl2ValueFromFlatmapTuple(m, key+".", ty.TupleElementTypes())
	case ty.IsMapType():
		val, err = hcl2ValueFromFlatmapMap(m, key+".", ty)
	case ty.IsListType():
		val, err = hcl2ValueFromFlatmapList(m, key+".", ty)
	case ty.IsSetType():
		val, err = hcl2ValueFromFlatmapSet(m, key+".", ty)
	default:
		err = fmt.Errorf("cannot decode %s from flatmap", ty.FriendlyName())
	}

	if err != nil {
		return cty.DynamicVal, err
	}
	return val, nil
}

func hcl2ValueFromFlatmapPrimitive(rawVal, key string, ty cty.Type) (cty.Value, error) {
	if rawVal == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}

	var err error
	val := cty.StringVal(rawVal)
	val, err = convert.Convert(val, ty)
	if err != nil {
		// This should never happen for _valid_ input, but flatmap data might
		// be tampered with by the user and become invalid.
		return cty.DynamicVal, fmt.Errorf("invalid value for %q in state: %w", key, err)
	}

	return val, nil
}

func hcl2ValueFromFlatmapObject(m map[string]string, prefix string, atys map[string]cty.Type, priorID string) (cty.Value, error) {
	vals := make(map[string]cty.Value, len(atys))
	for name, aty := range atys {
		var val cty.Value
		var err error
		switch {
		case priorID != "" && name == "id" && aty.IsPrimitiveType():
			val, err = hcl2ValueFromFlatmapPrimitive(priorID, name, aty)
		case aty.IsObjectType() && !hcl2ValueFromFlatmapValueExists(m, prefix+name, aty):
			// Providers tell an unset object from one without values.
			val = cty.NullVal(aty)
		default:
			val, err = hcl2ValueFromFlatmapValue(m, prefix+name, aty)
		}
		if err != nil {
			return cty.DynamicVal, err
		}
		vals[name] = val
	}
	return cty.ObjectVal(vals), nil
}

func hcl2ValueFromFlatmapTuple(m map[string]string, prefix string, etys []cty.Type) (cty.Value, error) {
	var vals []cty.Value

	// if the container is unknown, there is no count string
	listName := strings.TrimRight(prefix, ".")
	if m[listName] == UnknownVariableValue {
		return cty.UnknownVal(cty.Tuple(etys)), nil
	}

	countStr, exists := m[prefix+"#"]
	if !exists {
		return cty.NullVal(cty.Tuple(etys)), nil
	}
	if countStr == UnknownVariableValue {
		return cty.UnknownVal(cty.Tuple(etys)), nil
	}

	count, err := strconv.Atoi(countStr)
	if err != nil {
		return cty.DynamicVal, fmt.Errorf("invalid count value for %q in state: %w", prefix, err)
	}
	if count != len(etys) {
		return cty.DynamicVal, fmt.Errorf("wrong number of values for %q in state: got %d, but need %d", prefix, count, len(etys))
	}

	vals = make([]cty.Value, len(etys))
	for i, ety := range etys {
		key := prefix + strconv.Itoa(i)
		val, err := hcl2ValueFromFlatmapValue(m, key, ety)
		if err != nil {
			return cty.DynamicVal, err
		}
		vals[i] = val
	}
	return cty.TupleVal(vals), nil
}

func hcl2ValueFromFlatmapMap(m map[string]string, prefix string, ty cty.Type) (cty.Value, error) {
	vals := make(map[string]cty.Value)
	ety := ty.ElementType()

	// if the container is unknown, there is no count string
	listName := strings.TrimRight(prefix, ".")
	if m[listName] == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}

	// We actually don't really care about the "count" of a map for our
	// purposes here, but we do need to check if it _exists_ in order to
	// recognize the difference between null (not set at all) and empty.
	if strCount, exists := m[prefix+"%"]; !exists {
		return cty.NullVal(ty), nil
	} else if strCount == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}

	for fullKey := range m {
		if !strings.HasPrefix(fullKey, prefix) {
			continue
		}

		key := fullKey[len(prefix):]
		if key == "%" {
			// Ignore the "count" key
			continue
		}

		valueKey := fullKey
		if !ety.IsPrimitiveType() {
			key, valueKey = hcl2ValueFromFlatmapMapElementKey(m, prefix, key, ety)
		}
		if _, exists := vals[key]; exists {
			continue
		}

		val, err := hcl2ValueFromFlatmapValue(m, valueKey, ety)
		if err != nil {
			return cty.DynamicVal, err
		}
		vals[key] = val
	}

	if len(vals) == 0 {
		return cty.MapValEmpty(ety), nil
	}
	return cty.MapVal(vals), nil
}

func hcl2ValueFromFlatmapMapElementKey(m map[string]string, prefix, key string, ty cty.Type) (string, string) {
	candidates := hcl2ValueFromFlatmapMapKeyCandidates(key)
	if ty.IsObjectType() {
		candidates = hcl2ValueFromFlatmapObjectMapKeyCandidates(key)
	}
	for _, candidate := range candidates {
		valueKey := prefix + candidate
		if !hcl2ValueFromFlatmapMapElementPathMatches(key, candidate, ty) {
			continue
		}
		if hcl2ValueFromFlatmapValueExists(m, valueKey, ty) {
			return candidate, valueKey
		}
	}

	if dot := strings.IndexByte(key, '.'); dot != -1 {
		key = key[:dot]
	}
	return key, prefix + key
}

func hcl2ValueFromFlatmapMapKeyCandidates(key string) []string {
	candidates := []string{key}
	for dot := strings.LastIndexByte(key, '.'); dot != -1; dot = strings.LastIndexByte(key[:dot], '.') {
		if dot == 0 {
			continue
		}
		candidates = append(candidates, key[:dot])
	}
	return candidates
}

func hcl2ValueFromFlatmapObjectMapKeyCandidates(key string) []string {
	var candidates []string
	for dot := strings.IndexByte(key, '.'); dot != -1; {
		candidates = append(candidates, key[:dot])
		next := strings.IndexByte(key[dot+1:], '.')
		if next == -1 {
			break
		}
		dot += next + 1
	}
	candidates = append(candidates, key)
	return candidates
}

func hcl2ValueFromFlatmapMapElementPathMatches(key, candidate string, ty cty.Type) bool {
	if ty.IsObjectType() {
		return hcl2ValueFromFlatmapMapObjectElementPathMatches(key, candidate, ty.AttributeTypes())
	}
	if !strings.HasPrefix(key, candidate+".") {
		return false
	}
	return hcl2ValueFromFlatmapMapValuePathMatches(key[len(candidate)+1:], ty)
}

func hcl2ValueFromFlatmapMapObjectElementPathMatches(key, candidate string, atys map[string]cty.Type) bool {
	if !strings.HasPrefix(key, candidate+".") {
		return false
	}
	return hcl2ValueFromFlatmapObjectAttributePathMatches(key[len(candidate)+1:], atys)
}

func hcl2ValueFromFlatmapObjectAttributePathMatches(path string, atys map[string]cty.Type) bool {
	for name, aty := range atys {
		if path == name {
			return true
		}
		if strings.HasPrefix(path, name+".") {
			return hcl2ValueFromFlatmapMapValuePathMatches(path[len(name)+1:], aty)
		}
	}
	return false
}

func hcl2ValueFromFlatmapMapValuePathMatches(path string, ty cty.Type) bool {
	switch {
	case ty.IsPrimitiveType(), ty == cty.DynamicPseudoType:
		return path == ""
	case ty.IsObjectType():
		return hcl2ValueFromFlatmapObjectAttributePathMatches(path, ty.AttributeTypes())
	case ty.IsTupleType():
		return hcl2ValueFromFlatmapTuplePathMatches(path, ty.TupleElementTypes())
	case ty.IsListType():
		return hcl2ValueFromFlatmapSeqPathMatches(path, ty.ElementType(), true)
	case ty.IsSetType():
		return hcl2ValueFromFlatmapSeqPathMatches(path, ty.ElementType(), false)
	case ty.IsMapType():
		return hcl2ValueFromFlatmapNestedMapPathMatches(path, ty.ElementType())
	default:
		return false
	}
}

func hcl2ValueFromFlatmapTuplePathMatches(path string, etys []cty.Type) bool {
	if path == "#" {
		return true
	}
	segment, rest, hasRest := strings.Cut(path, ".")
	index, err := strconv.Atoi(segment)
	if err != nil || index < 0 || index >= len(etys) {
		return false
	}
	if !hasRest {
		return etys[index].IsPrimitiveType() || etys[index] == cty.DynamicPseudoType
	}
	return hcl2ValueFromFlatmapMapValuePathMatches(rest, etys[index])
}

func hcl2ValueFromFlatmapSeqPathMatches(path string, ety cty.Type, requireIndex bool) bool {
	if path == "#" {
		return true
	}
	segment, rest, hasRest := strings.Cut(path, ".")
	if segment == "" {
		return false
	}
	if requireIndex {
		if _, err := strconv.Atoi(segment); err != nil {
			return false
		}
	}
	if !hasRest {
		return ety.IsPrimitiveType() || ety == cty.DynamicPseudoType
	}
	return hcl2ValueFromFlatmapMapValuePathMatches(rest, ety)
}

func hcl2ValueFromFlatmapNestedMapPathMatches(path string, ety cty.Type) bool {
	if path == "%" {
		return true
	}
	if path == "" {
		return false
	}
	if ety.IsPrimitiveType() || ety == cty.DynamicPseudoType {
		return true
	}
	_, rest, hasRest := strings.Cut(path, ".")
	if !hasRest {
		return false
	}
	return hcl2ValueFromFlatmapMapValuePathMatches(rest, ety)
}

func hcl2ValueFromFlatmapValueExists(m map[string]string, key string, ty cty.Type) bool {
	switch {
	case ty.IsPrimitiveType():
		if m[key] == UnknownVariableValue {
			return true
		}
		_, exists := m[key]
		return exists
	case ty.IsObjectType():
		return hcl2ValueFromFlatmapObjectValueExists(m, key+".", ty.AttributeTypes())
	case ty.IsTupleType(), ty.IsListType(), ty.IsSetType():
		if m[key] == UnknownVariableValue {
			return true
		}
		_, exists := m[key+".#"]
		return exists
	case ty.IsMapType():
		if m[key] == UnknownVariableValue {
			return true
		}
		_, exists := m[key+".%"]
		return exists
	default:
		return false
	}
}

func hcl2ValueFromFlatmapObjectValueExists(m map[string]string, prefix string, atys map[string]cty.Type) bool {
	for name, aty := range atys {
		key := prefix + name
		if hcl2ValueFromFlatmapValueExists(m, key, aty) {
			return true
		}
		for attributeKey := range m {
			if strings.HasPrefix(attributeKey, key+".") {
				return true
			}
		}
	}
	return false
}

// FlatmapListCount bounds sparse list expansion in both state and configuration.
// Null elements have no flatmap entry, so allow a limited number of missing keys.
func FlatmapListCount(m map[string]string, prefix string) (int, error) {
	count, err := strconv.Atoi(m[prefix+"#"])
	if err != nil {
		return 0, fmt.Errorf("invalid count value for %q in state: %w", prefix, err)
	}
	const maxUnrepresentedItems = 1 << 16
	if count < 0 || count-len(m) > maxUnrepresentedItems {
		return 0, fmt.Errorf("invalid list count for %q in state: %d", prefix, count)
	}
	return count, nil
}

func hcl2ValueFromFlatmapList(m map[string]string, prefix string, ty cty.Type) (cty.Value, error) {
	var vals []cty.Value

	// if the container is unknown, there is no count string
	listName := strings.TrimRight(prefix, ".")
	if m[listName] == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}

	countStr, exists := m[prefix+"#"]
	if !exists {
		return cty.NullVal(ty), nil
	}
	if countStr == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}

	count, err := FlatmapListCount(m, prefix)
	if err != nil {
		return cty.DynamicVal, err
	}
	ety := ty.ElementType()
	if count == 0 {
		return cty.ListValEmpty(ety), nil
	}

	vals = make([]cty.Value, count)
	for i := 0; i < count; i++ {
		key := prefix + strconv.Itoa(i)
		val, err := hcl2ValueFromFlatmapValue(m, key, ety)
		if err != nil {
			return cty.DynamicVal, err
		}
		vals[i] = val
	}

	return cty.ListVal(vals), nil
}

// FlatmapSetKeys groups fields by their element index or legacy SDK hash.
// Null elements leave no key, but a set can contain at most one null.
func FlatmapSetKeys(m map[string]string, prefix string) (keys map[string]struct{}, missing bool, err error) {
	count, err := strconv.Atoi(m[prefix+"#"])
	if err != nil {
		return nil, false, fmt.Errorf("invalid count value for %q in state: %w", prefix, err)
	}
	keys = make(map[string]struct{})
	for fullKey := range m {
		subKey, ok := strings.CutPrefix(fullKey, prefix)
		if !ok || subKey == "#" {
			continue
		}
		index, _, _ := strings.Cut(subKey, ".")
		keys[fullKey[:len(prefix)+len(index)]] = struct{}{}
	}
	if count < len(keys) || count > len(keys)+1 {
		return nil, false, fmt.Errorf("invalid set count for %q in state: %d for %d element keys", prefix, count, len(keys))
	}
	return keys, count > len(keys), nil
}

func hcl2ValueFromFlatmapSet(m map[string]string, prefix string, ty cty.Type) (cty.Value, error) {
	if m[strings.TrimSuffix(prefix, ".")] == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}
	strCount, exists := m[prefix+"#"]
	if !exists {
		return cty.NullVal(ty), nil
	}
	if strCount == UnknownVariableValue {
		return cty.UnknownVal(ty), nil
	}

	keys, missing, err := FlatmapSetKeys(m, prefix)
	if err != nil {
		return cty.DynamicVal, err
	}
	ety := ty.ElementType()
	if len(keys) == 0 && !missing {
		return cty.SetValEmpty(ety), nil
	}
	vals := make([]cty.Value, 0, len(keys)+1)
	for key := range keys {
		val, err := hcl2ValueFromFlatmapValue(m, key, ety)
		if err != nil {
			return cty.DynamicVal, err
		}
		vals = append(vals, val)
	}
	if missing {
		// Objects have no count marker. Keep the legacy interpretation of
		// an unrepresented singleton block as an object with null fields.
		if ety.IsObjectType() && len(keys) == 0 {
			object := make(map[string]cty.Value)
			for attr, ty := range ety.AttributeTypes() {
				object[attr] = cty.NullVal(ty)
			}
			vals = append(vals, cty.ObjectVal(object))
		} else {
			vals = append(vals, cty.NullVal(ety))
		}
	}
	return cty.SetVal(vals), nil
}
