package config

import "time"

func (e *env) broker(j *Jobs) {
	j.Connect = e.duration("RABBITMQ_CONNECT_TIMEOUT", 5*time.Second)
	j.Close = e.duration("RABBITMQ_CLOSE_TIMEOUT", time.Second)
	j.Heartbeat = e.duration("RABBITMQ_HEARTBEAT", 10*time.Second)
	if j.Heartbeat%time.Second != 0 || j.Heartbeat > 65535*time.Second {
		e.invalid("RABBITMQ_HEARTBEAT")
	}
}
