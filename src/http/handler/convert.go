package handler

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"

	"github.com/daniellavrushin/b4/capture"
	"github.com/daniellavrushin/b4/config"
	"github.com/daniellavrushin/b4/convert"
	"github.com/daniellavrushin/b4/log"
	"github.com/google/uuid"
)

func (api *API) RegisterConvertApi() {
	api.mux.HandleFunc("/api/convert/tools", api.handleConvertTools)
	api.mux.HandleFunc("/api/convert/analyze", api.handleConvertAnalyze)
	api.mux.HandleFunc("/api/convert/apply", api.handleConvertApply)
}

type convertRequest struct {
	Text           string              `json:"text"`
	Tool           string              `json:"tool"`
	Version        string              `json:"version"`
	NamePrefix     string              `json:"name_prefix"`
	Domains        []string            `json:"domains"`
	ProfileDomains map[string][]string `json:"profile_domains"`
}

func (r convertRequest) options() convert.Options {
	var perProfile map[int][]string
	for key, domains := range r.ProfileDomains {
		idx, err := strconv.Atoi(key)
		if err != nil || idx < 0 {
			continue
		}
		if perProfile == nil {
			perProfile = map[int][]string{}
		}
		perProfile[idx] = normalizeDomains(domains)
	}
	return convert.Options{
		Tool:           r.Tool,
		Version:        r.Version,
		NamePrefix:     r.NamePrefix,
		Domains:        normalizeDomains(r.Domains),
		ProfileDomains: perProfile,
	}
}

func normalizeDomains(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, d := range in {
		d = normalizeDomain(d)
		if d == "" || seen[d] {
			continue
		}
		seen[d] = true
		out = append(out, d)
	}
	return out
}

// @Summary List supported source tools for conversion
// @Tags Convert
// @Produce json
// @Success 200 {array} convert.ToolInfo
// @Security BearerAuth
// @Router /convert/tools [get]
func (api *API) handleConvertTools(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	tools, err := convert.Tools()
	if err != nil {
		writeAPIError(w, ErrInternal("Failed to load converter rules"))
		return
	}
	sendResponse(w, tools)
}

// @Summary Analyze a byedpi or zapret command line without applying it
// @Tags Convert
// @Accept json
// @Produce json
// @Param body body convertRequest true "Command line to analyze"
// @Success 200 {object} convert.Result
// @Security BearerAuth
// @Router /convert/analyze [post]
func (api *API) handleConvertAnalyze(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req convertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	res, err := api.runConvert(req)
	if err != nil {
		writeAPIError(w, err)
		return
	}
	sendResponse(w, res)
}

// @Summary Convert a byedpi or zapret command line and create the resulting sets
// @Tags Convert
// @Accept json
// @Produce json
// @Param body body convertRequest true "Command line to convert"
// @Success 201 {object} handler.ConvertApplyResult
// @Security BearerAuth
// @Router /convert/apply [post]
func (api *API) handleConvertApply(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	var req convertRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeAPIError(w, ErrInvalidJSON())
		return
	}
	res, err := api.runConvert(req)
	if err != nil {
		writeAPIError(w, err)
		return
	}

	if !res.Applicable {
		writeAPIError(w, ErrBadRequest(convertNothingApplicable+
			"Analyze the configuration to see which options were not understood"))
		return
	}

	oldCfg := api.getCfg()
	newCfg := oldCfg.Clone()
	created, moved, err := api.stageConvertedSets(newCfg, res.Sets)
	if err != nil {
		writeAPIError(w, err)
		return
	}

	if err := api.saveAndPushConfig(newCfg); err != nil {
		log.Errorf("Failed to save config after converting %s command line: %v", res.Tool, err)
		writeAPIError(w, err)
		return
	}
	if api.PerformSoftRestart(newCfg, oldCfg) {
		log.Infof("Soft restart completed successfully")
	}

	log.Infof("Converted %s configuration into %d set(s)", res.Tool, len(created))
	res.Sets = derefSets(created)
	setJsonHeader(w)
	w.WriteHeader(http.StatusCreated)
	json.NewEncoder(w).Encode(ConvertApplyResult{Result: res, MovedFrom: moved})
}

const convertNothingApplicable = "None of the options that do the bypass were recognized, so the sets would carry no strategy. "

func (api *API) stageConvertedSets(cfg *config.Config, sets []config.SetConfig) ([]*config.SetConfig, []DomainReassignment, error) {
	created := assignSetIDs(sets)
	if err := api.installConvertPayloads(created); err != nil {
		return nil, nil, err
	}
	for _, set := range created {
		config.ApplySetDefaults(set)
		api.initializeSetDefaults(set)
		api.loadTargetsForSetCached(set)
	}
	uniqueSetNames(created, cfg.Sets)

	var moved []DomainReassignment
	if domains := releasableDomains(created); len(domains) > 0 {
		moved = api.releaseDomainsFromOtherSets(cfg.Sets, "", domains)
	}
	cfg.Sets = append(created, cfg.Sets...)
	return created, moved, nil
}

func (api *API) installConvertPayloads(sets []*config.SetConfig) error {
	var manager *capture.Manager
	install := func(set *config.SetConfig, protocol, path string, file *string, data []byte, limit int) error {
		name, pending := strings.CutPrefix(*file, convert.PendingPayloadPrefix)
		if !pending {
			return nil
		}
		status := http.StatusInternalServerError
		var rel string
		var err error
		if limit > 0 && len(data) > limit {
			status = http.StatusBadRequest
			err = fmt.Errorf("the payload is %d bytes, more than the %d bytes an import may carry", len(data), limit)
		} else {
			if manager == nil {
				manager = capture.GetManager(api.getCfg())
			}
			rel, err = manager.SaveImportedPayload(protocol, name, data)
		}
		if err != nil {
			log.Errorf("Convert: could not save the %s fake payload of set %q: %v", protocol, set.Name, err)
			message := fmt.Sprintf("The %s fake payload of set %q could not be saved to the captures folder: %v", protocol, set.Name, err)
			return &APIError{
				Status:  status,
				Code:    "payload_install_failed",
				Message: message,
				Fields: []FieldError{{
					Path:    path,
					Code:    "payload_install_failed",
					Message: message,
					Params:  map[string]any{"set": set.Name, "protocol": protocol, "reason": err.Error()},
				}},
			}
		}
		*file = rel
		return nil
	}
	for _, set := range sets {
		if err := install(set, "tls", "faking.payload_file", &set.Faking.PayloadFile, set.Faking.PayloadData, config.MaxImportedPayloadBytes); err != nil {
			return err
		}
		if err := install(set, "quic", "udp.fake_payload_file", &set.UDP.FakePayloadFile, set.UDP.FakePayloadData, 0); err != nil {
			return err
		}
	}
	return nil
}

type ConvertApplyResult struct {
	*convert.Result
	MovedFrom []DomainReassignment `json:"moved_from,omitempty"`
}

func releasableDomains(created []*config.SetConfig) []string {
	var out []string
	for _, set := range created {
		if set == nil || !set.Enabled || set.HasPortFilter() {
			continue
		}
		out = append(out, set.Targets.SNIDomains...)
	}
	return out
}

func uniqueSetNames(created []*config.SetConfig, existing []*config.SetConfig) {
	taken := make(map[string]bool, len(existing))
	for _, s := range existing {
		if s != nil {
			taken[strings.ToLower(s.Name)] = true
		}
	}
	for _, s := range created {
		name := s.Name
		for n := 2; taken[strings.ToLower(name)]; n++ {
			name = s.Name + " " + strconv.Itoa(n)
		}
		s.Name = name
		taken[strings.ToLower(name)] = true
	}
}

func (api *API) runConvert(req convertRequest) (*convert.Result, error) {
	res, err := convert.Analyze(req.Text, req.options())
	if err != nil {
		var notConvertible *convert.NotConvertibleError
		if errors.As(err, &notConvertible) {
			return nil, ErrBadRequest("These options are " + notConvertible.Label +
				", which b4 cannot convert yet: it keeps its bypass strategies in Lua scripts rather than in options. Supported: " +
				supportedToolList())
		}
		switch {
		case errors.Is(err, convert.ErrNothingToParse):
			return nil, ErrBadRequest("No recognizable options were found in the supplied text")
		case errors.Is(err, convert.ErrUnsupportedTool):
			return nil, ErrBadRequest("These options belong to a tool b4 cannot convert yet. Supported: " +
				supportedToolList())
		}
		return nil, ErrBadRequest(err.Error())
	}
	return res, nil
}

func supportedToolList() string {
	tools, err := convert.Tools()
	if err != nil {
		return "none"
	}
	names := make([]string, 0, len(tools))
	for _, t := range tools {
		names = append(names, t.Label)
	}
	if len(names) == 0 {
		return "none"
	}
	return strings.Join(names, ", ")
}

func assignSetIDs(sets []config.SetConfig) []*config.SetConfig {
	ids := make(map[string]string, len(sets))
	out := make([]*config.SetConfig, 0, len(sets))
	for i := range sets {
		set := sets[i]
		ids[set.Id] = uuid.New().String()
		set.Id = ids[set.Id]
		out = append(out, &set)
	}
	for _, set := range out {
		if set.Escalate.To == "" {
			continue
		}
		if id, ok := ids[set.Escalate.To]; ok {
			set.Escalate.To = id
			continue
		}
		set.Escalate.To = ""
	}
	return out
}

func derefSets(sets []*config.SetConfig) []config.SetConfig {
	out := make([]config.SetConfig, 0, len(sets))
	for _, s := range sets {
		out = append(out, *s)
	}
	return out
}
