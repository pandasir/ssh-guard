package sshproxy

// terminalOSC observes bounded OSC strings without altering the PTY stream.
// It is used only by the stdout pump of an authenticated session.
type terminalOSC struct {
	state    uint8
	payload  []byte
	overflow bool
}

func (o *terminalOSC) feed(data []byte, emit func([]byte)) {
	const (
		text = iota
		escape
		osc
		oscEscape
		maxOSCBytes = 4096
	)
	for _, b := range data {
		switch o.state {
		case text:
			if b == 0x1b {
				o.state = escape
			}
		case escape:
			switch b {
			case ']':
				o.state = osc
			case 0x1b:
			default:
				o.state = text
			}
		case osc:
			switch b {
			case 0x07:
				if !o.overflow {
					emit(o.payload)
				}
				o.state = text
				o.payload, o.overflow = o.payload[:0], false
			case 0x1b:
				o.state = oscEscape
			case 0x18, 0x1a:
				o.state = text
				o.payload, o.overflow = o.payload[:0], false
			default:
				if len(o.payload) == maxOSCBytes {
					o.overflow = true
				} else if !o.overflow {
					o.payload = append(o.payload, b)
				}
			}
		case oscEscape:
			if b == '\\' {
				if !o.overflow {
					emit(o.payload)
				}
				o.state = text
				o.payload, o.overflow = o.payload[:0], false
			} else {
				// An escape inside the string invalidates its entire body.
				o.state, o.overflow = osc, true
			}
		}
	}
}
