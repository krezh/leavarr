package media

import "fmt"

// What says what is protected, such as "Some Show season 2 episode 3".
func (p *Protection) What() string {
	text := p.Name
	if p.Season == nil {
		return text
	}
	if *p.Season == 0 {
		text += " specials"
	} else {
		text += fmt.Sprintf(" season %d", *p.Season)
	}
	if p.Episode != nil {
		text += fmt.Sprintf(" episode %d", *p.Episode)
	}
	return text
}
