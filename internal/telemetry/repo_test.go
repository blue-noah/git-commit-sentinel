package telemetry

import "testing"

func TestClassifyRemote(t *testing.T) {
	remote := func(host, path string) Repo { return Repo{Kind: RepoRemote, Host: host, Path: path} }
	cases := []struct {
		url  string
		want Repo
	}{
		{"git@github.com:Blue-Noah/Repo.git", remote("github.com", "blue-noah/repo")},
		{"https://github.com/blue-noah/repo", remote("github.com", "blue-noah/repo")},
		{"https://jdoe:s3cr3t@Bitbucket.Example.com:8443/scm/PROJ/repo.git", remote("bitbucket.example.com", "proj/repo")},
		{"ssh://git@bitbucket.example.com:7999/proj/repo.git", remote("bitbucket.example.com", "proj/repo")},
		{"ssh://git@bitbucket.example.com:7999/~jdoe/scratch.git", Repo{Kind: RepoPersonal}},
		{"https://bitbucket.example.com/scm/~jdoe/scratch.git", Repo{Kind: RepoPersonal}},
		{"", Repo{Kind: RepoLocal}},
		{"/home/jdoe/repos/x.git", Repo{Kind: RepoLocal}},
		{"../x", Repo{Kind: RepoLocal}},
		{`C:\Users\jdoe\x`, Repo{Kind: RepoLocal}},
		{"C:/Users/jdoe/x", Repo{Kind: RepoLocal}},
		{"file:///home/jdoe/x.git", Repo{Kind: RepoLocal}},
		{"https://github.com/blue-noah/my%20repo", Repo{Kind: RepoLocal}},
		{"https://[::1]/x/y", Repo{Kind: RepoLocal}},
		{"https://github.com/", Repo{Kind: RepoLocal}},
		{"https://%zz", Repo{Kind: RepoLocal}},
	}
	for _, c := range cases {
		t.Run("given "+c.url+" when classifying then it is "+c.want.Kind, func(t *testing.T) {
			if got := ClassifyRemote(c.url); got != c.want {
				t.Errorf("ClassifyRemote(%q) = %+v, want %+v", c.url, got, c.want)
			}
		})
	}
}
