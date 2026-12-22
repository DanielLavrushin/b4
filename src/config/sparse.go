package config

import (
	"encoding/json"
	"reflect"
)

func toMap(v interface{}) (map[string]interface{}, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var m map[string]interface{}
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func isEmptyOrNil(v interface{}) bool {
	if v == nil {
		return true
	}
	if arr, ok := v.([]interface{}); ok && len(arr) == 0 {
		return true
	}
	return false
}

func sparsifyMap(current, defaults map[string]interface{}) map[string]interface{} {
	result := make(map[string]interface{})
	for key, val := range current {
		defVal, hasDefault := defaults[key]
		if !hasDefault {
			result[key] = val
			continue
		}

		curMap, curIsMap := val.(map[string]interface{})
		defMap, defIsMap := defVal.(map[string]interface{})
		if curIsMap && defIsMap {
			sparse := sparsifyMap(curMap, defMap)
			if len(sparse) > 0 {
				result[key] = sparse
			}
			continue
		}

		if isEmptyOrNil(val) && isEmptyOrNil(defVal) {
			continue
		}

		if !reflect.DeepEqual(val, defVal) {
			result[key] = val
		}
	}
	return result
}

func SparsifySetMap(setMap map[string]interface{}) (map[string]interface{}, error) {
	defaultSet := NewSetConfig()
	defSetMap, err := toMap(&defaultSet)
	if err != nil {
		return nil, err
	}
	return sparsifySet(setMap, defSetMap), nil
}

func sparsifySet(setMap, defSetMap map[string]interface{}) map[string]interface{} {
	sparse := sparsifyMap(setMap, defSetMap)
	frag, _ := setMap["fragmentation"].(map[string]interface{})
	udp, _ := setMap["udp"].(map[string]interface{})
	dns, _ := setMap["dns"].(map[string]interface{})
	reverse := mapBool(frag, "reverse_order", DefaultSetConfig.Fragmentation.ReverseOrder)
	mode, _ := udp["mode"].(string)
	sparseFragmentOrder(sparse, "udp", udp, ImpliedFragmentOrder(NormalizeUDPMode(mode) == UDPModeFake, reverse))
	sparseFragmentOrder(sparse, "dns", dns, ImpliedFragmentOrder(mapBool(dns, "fragment_query", DefaultSetConfig.DNS.FragmentQuery), reverse))
	return sparse
}

func mapBool(m map[string]interface{}, key string, def bool) bool {
	if v, ok := m[key].(bool); ok {
		return v
	}
	return def
}

func sparseFragmentOrder(sparse map[string]interface{}, block string, full map[string]interface{}, implied string) {
	order, _ := full["fragment_order"].(string)
	sub, _ := sparse[block].(map[string]interface{})
	if order == "" || order == implied {
		if sub != nil {
			delete(sub, "fragment_order")
			if len(sub) == 0 {
				delete(sparse, block)
			}
		}
		return
	}
	if sub == nil {
		sub = make(map[string]interface{})
		sparse[block] = sub
	}
	sub["fragment_order"] = order
}

func SetToMap(set *SetConfig) (map[string]interface{}, error) {
	return toMap(set)
}

func MarshalSparse(cfg *Config) ([]byte, error) {
	sparse, err := SparseMap(cfg)
	if err != nil {
		return nil, err
	}
	return json.MarshalIndent(sparse, "", "  ")
}

func SparseMap(cfg *Config) (map[string]interface{}, error) {
	cfgMap, err := toMap(cfg)
	if err != nil {
		return nil, err
	}

	defaultCfg := NewConfig()
	defMap, err := toMap(&defaultCfg)
	if err != nil {
		return nil, err
	}

	cfgSets, _ := cfgMap["sets"].([]interface{})
	delete(cfgMap, "sets")
	delete(defMap, "sets")

	sparse := sparsifyMap(cfgMap, defMap)

	sparse["version"] = cfg.Version

	defaultSet := NewSetConfig()
	defSetMap, err := toMap(&defaultSet)
	if err != nil {
		return nil, err
	}

	sparseSets := make([]interface{}, 0, len(cfgSets))
	for _, rawSet := range cfgSets {
		setMap, ok := rawSet.(map[string]interface{})
		if !ok {
			sparseSets = append(sparseSets, rawSet)
			continue
		}
		sparseSet := sparsifySet(setMap, defSetMap)
		sparseSet["id"] = setMap["id"]
		sparseSet["name"] = setMap["name"]
		if enabled, ok := setMap["enabled"]; ok {
			sparseSet["enabled"] = enabled
		}
		sparseSets = append(sparseSets, sparseSet)
	}
	sparse["sets"] = sparseSets

	if sys, ok := sparse["system"].(map[string]interface{}); ok {
		if checker, ok := sys["checker"].(map[string]interface{}); ok {
			mark := cfg.MainInjectedMark()
			if v, ok := checker["discovery_flow_mark"].(float64); ok && uint(v) == mark+1 {
				delete(checker, "discovery_flow_mark")
			}
			if v, ok := checker["discovery_injected_mark"].(float64); ok && uint(v) == mark+2 {
				delete(checker, "discovery_injected_mark")
			}
			if len(checker) == 0 {
				delete(sys, "checker")
			}
			if len(sys) == 0 {
				delete(sparse, "system")
			}
		}
	}

	return sparse, nil
}
