package app

func newTestTeamService(repository TeamRepository) TeamService {
	return NewTeamService(repository)
}
