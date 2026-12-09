package app

// NewTestPasswordHasher создаёт дешёвый хешер только для тестов.
func NewTestPasswordHasher() PasswordHasher {
	return PasswordHasher{iterations: 1}
}

func newTestTeamService(repository TeamRepository) TeamService {
	return NewTeamService(repository, NewTestPasswordHasher())
}
