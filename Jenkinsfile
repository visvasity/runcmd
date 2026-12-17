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

// Every stage records its test results, which Jenkins shows per build (Test
// Result), per test across builds, and in the Test Results Analyzer. A test's
// class there is its platform and package, as in Windows.runcmd, so that the
// same test on the three platforms shows as three tests. gotestsum, which
// writes the results, comes from the Go module proxy.
def gotestsum = 'gotest.tools/gotestsum@v1.13.0'

// Jenkins runs with the file mode mask 077, and tests that look at the modes
// of the files they make expect the mask of an ordinary session. On Windows,
// sh runs in Git for Windows' bash.
def test = { platform ->
    timeout(time: 20, unit: 'MINUTES') {
        deleteDir()
        unstash 'source'
        try {
            sh "umask 022 && go build ./... && go run ${gotestsum} --junitfile test-report.xml --junitfile-testcase-classname full --format standard-verbose -- -count=1 ./..."
        } finally {
            if (fileExists('test-report.xml')) {
                // Jenkins splits a class name at its last dot into a package
                // and a class, so the dots in the Go package path become
                // underscores before the platform is put in front.
                sh """sed -E -i.orig -e ':a' -e 's/(classname="[^"]*)[.]/\\1_/' -e 'ta' -e 's#classname="(github_com/visvasity/)?#classname="${platform}.#' test-report.xml"""
                junit testResults: 'test-report.xml'
            } else {
                // The build failed, or gotestsum could not be fetched; the
                // stage fails then anyway.
                echo "WARNING: ${platform}: no test-report.xml, so no test results were recorded"
            }
        }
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
            'Linux': { node('built-in') { test('Linux') } },
            'macOS': { node('macos') { test('macOS') } },
            'Windows': { node('windows') { test('Windows') } },
        )
    }
    outcome = 'Successful'
} finally {
    gerritReview message: "Build ${outcome}: ${env.BUILD_URL}"
}
