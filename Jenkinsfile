// Builds runcmd and runs its tests on Linux, macOS and Windows, because its
// process and lock handling differs on each. The Linux stage runs on the
// controller, and the others on agents labelled macos and windows.
//
// Gerrit's shared pipeline runs this file in place of its own, outside of any
// node, so this file allocates its nodes and reports the outcome to Gerrit.
//
// Only the controller checks the change out and downloads the Go modules, and
// the stages test a copy of its tree with the modules vendored, so that the
// agents need no access to Gerrit or to the private modules on GitHub.

// Jenkins runs with the file mode mask 077, and tests that look at the modes
// of the files they make expect the mask of an ordinary session. On Windows,
// sh runs in Git for Windows' bash.
def test = {
    timeout(time: 20, unit: 'MINUTES') {
        deleteDir()
        unstash 'source'
        sh 'umask 022 && go build ./... && go test -v -count=1 ./...'
    }
}

def outcome = 'Failed'
try {
    stage('Checkout') {
        node('built-in') {
            deleteDir()
            checkout scm
            sh 'go mod vendor'
            stash name: 'source', includes: '**'
        }
    }
    stage('Test') {
        parallel(
            'Linux': { node('built-in') { test() } },
            'macOS': { node('macos') { test() } },
            'Windows': { node('windows') { test() } },
        )
    }
    outcome = 'Successful'
} finally {
    gerritReview message: "Build ${outcome}: ${env.BUILD_URL}"
}
