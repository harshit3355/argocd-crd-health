// Command gitserver serves the e2e manifests as a Git repository over smart
// HTTP (git http-backend behind net/http/cgi), so Argo CD can sync from inside
// the kind cluster. The repository is built at start-up from /repo-src.
package main

import (
	"log"
	"net/http"
	"net/http/cgi"
	"os"
	"os/exec"
)

func git(dir string, args ...string) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Stdout, cmd.Stderr = os.Stderr, os.Stderr
	if err := cmd.Run(); err != nil {
		log.Fatalf("git %v: %v", args, err)
	}
}

func main() {
	const work, root = "/tmp/work", "/tmp/srv" // writable by the non-root user
	if err := os.CopyFS(work, os.DirFS("/repo-src")); err != nil {
		log.Fatal(err)
	}
	git(work, "init", "-q", "-b", "main")
	git(work, "add", ".")
	git(work, "-c", "user.name=e2e", "-c", "user.email=e2e@example.com", "commit", "-q", "-m", "e2e manifests")
	git("/", "clone", "-q", "--bare", work, root+"/repo.git")

	gitPath, err := exec.LookPath("git")
	if err != nil {
		log.Fatal(err)
	}
	h := &cgi.Handler{Path: gitPath, Args: []string{"http-backend"}, Env: []string{"GIT_PROJECT_ROOT=" + root, "GIT_HTTP_EXPORT_ALL=1"}}
	log.Print("serving http://:8080/repo.git")
	log.Fatal(http.ListenAndServe(":8080", h))
}
