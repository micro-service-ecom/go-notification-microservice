package config

func (e *env) queue(j *Jobs, development bool) {
	replicas := 3
	if development || setting("PMF_COMPOSE", "") == "true" {
		replicas = 1
	}
	j.Replicas = e.integer("QUEUE_REPLICAS", replicas, 1, 255)
	j.Capacity = e.integer("QUEUE_CAPACITY", 100000, 1, 2147483647)
	j.Limit = e.integer("QUEUE_DELIVERY_LIMIT", 20, 1, 2147483647)
}
