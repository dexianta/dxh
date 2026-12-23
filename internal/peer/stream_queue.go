package peer

import (
	"os"

	"github.com/dexianta/dxh/internal/core"
	"github.com/dexianta/dxh/internal/store"
	"github.com/dexianta/dxh/internal/uploads"
)

// queueActionForPeer runs send_queued (send the next queued prompt now, as Enter on an empty
// composer does on this host), remove_queued (drop the last one, if it's still act.QueueID) or
// send_prompt_now on session tid. It can wait on the harness for seconds.
func (s *Server) queueActionForPeer(p store.PeerRecord, tid string, act StreamAction) StreamEnvelope {
	frame := StreamEnvelope{Type: "action_result", ReplyTo: act.ID}
	sn, ok := s.mgr.SnapshotMeta(tid)
	switch {
	case !ok || sn.Task.Archived || !peerCanAccessTask(p, sn.Task):
		frame.Error = "task is not accessible to this peer"
		return frame
	case p.MaxPermission == core.PermAsk && sn.Task.PermissionMode == core.PermAuto:
		frame.Error = "peer max_permission=ask cannot prompt an auto-permission session"
		return frame
	}
	var err error
	switch act.Type {
	case "send_queued":
		err = s.mgr.SendQueuedNow(tid)
	case "send_prompt_now":
		var atts []core.Attachment
		if len(act.Images) > 0 {
			imgs := make([]uploads.Image, len(act.Images))
			for i, im := range act.Images {
				imgs[i] = uploads.Image{Name: im.Name, Data: im.Data}
			}
			atts, err = uploads.Save(imgs, MaxStreamImages, MaxStreamImageBytes)
			if err != nil {
				frame.Error = err.Error()
				return frame
			}
		}
		err = s.mgr.SendPromptNowWithAttachments(tid, act.Text, atts)
		if err != nil {
			for _, a := range atts {
				_ = os.Remove(a.Path)
			}
		}
	case "remove_queued":
		_, _, err = s.mgr.TakeQueuedPrompt(tid, act.QueueID)
	}
	if err != nil {
		frame.Error = err.Error()
		return frame
	}
	frame.OK = true
	return frame
}
