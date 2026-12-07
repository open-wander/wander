// Copyright (c) HashiCorp, Inc.
// SPDX-License-Identifier: MPL-2.0

package jobspec

import "maps"

// flattenMapSlice flattens any occurrences of []map[string]interface{} into
// map[string]interface{}.
func flattenMapSlice(m map[string]any) map[string]any {
	newM := make(map[string]any, len(m))

	for k, v := range m {
		var newV any

		switch mapV := v.(type) {
		case []map[string]any:
			// Recurse into each map and flatten values
			newMap := map[string]any{}
			for _, innerM := range mapV {
				maps.Copy(newMap, flattenMapSlice(innerM))
			}
			newV = newMap

		case map[string]any:
			// Recursively flatten maps
			newV = flattenMapSlice(mapV)

		default:
			newV = v
		}

		newM[k] = newV
	}

	return newM
}
