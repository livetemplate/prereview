package review

import (
	"github.com/livetemplate/handcar/internal/skills"
	"github.com/livetemplate/livetemplate"
)

// SkillReload reports whether this launch refreshed any agent's handcar
// skill, so the notice asks you to reload it in that agent.
func (s HandcarState) SkillReload() bool { return skills.AnyRefreshed(s.SkillNotice, "") }

// DismissSkillNotice hides the #208 skill notice for the rest of this launch,
// on every tab that mounts after it.
func (c *HandcarController) DismissSkillNotice(state HandcarState, ctx *livetemplate.Context) (HandcarState, error) {
	c.skillNoticeOff.Store(true)
	state.SkillNotice = nil
	return state, nil
}
