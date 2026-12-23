package services

// PanelTextRequest asks for a text of a panel that its model has the beginning of.
type PanelTextRequest struct {
	// Plugin, Slot, Template and Context say which panel it is, Revision which
	// state of it.
	Plugin, Slot, Template, Context string
	Revision                        uint64
	// Key is the block's key (k) in the model.
	Key string
}

// PanelText is the whole of a long text of a panel's state (ui.Result.Texts). It
// is known for as long as that state may be on screen; whoever asks too late asks
// again with the revision that is there now. No cluster is asked.
func (s *PluginService) PanelText(req PanelTextRequest) (string, error) {
	panels := s.actionPanels()
	if panels == nil {
		return "", refusal(RefusedUnsupported, "plugin panels are not served here")
	}
	shown, ok := panels.Shown(req.Revision)
	p := shown.Request
	if ok = ok && p.Plugin == req.Plugin && p.Slot == req.Slot && p.TemplateID == req.Template && p.Context == req.Context; !ok {
		return "", refusal(RefusedRevision, "what is shown is out of date")
	}
	text, ok := shown.Texts[req.Key]
	if !ok {
		return "", refusal(RefusedNoAction, "the view has no such text")
	}
	return text, nil
}
