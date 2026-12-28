package mcpserver

// ReadQueries は、読み取りのツールが実行する GraphQL の操作を、ツールの名前ごとに返す。
func ReadQueries() map[string]string {
	queries := map[string]string{}
	for _, t := range toolList() {
		if t.readOnly && t.query != "" {
			queries[t.name] = t.query
		}
	}

	return queries
}
