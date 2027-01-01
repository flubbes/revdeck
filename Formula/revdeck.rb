class Revdeck < Formula
  desc "Read-only live board for open Forgejo and GitHub pull requests"
  homepage "https://github.com/flubbes/revdeck"
  url "https://github.com/flubbes/revdeck.git",
      tag: "v0.3.4" # x-release-please-version
  license "MIT"
  head "https://github.com/flubbes/revdeck.git", branch: "main"

  depends_on "go" => :build

  def install
    ldflags = %W[-X github.com/flubbes/revdeck/internal/cli.Version=#{version}]
    system "go", "build", *std_go_args(ldflags: ldflags), "./cmd/revdeck"
  end

  test do
    assert_equal "revdeck #{version}", shell_output("#{bin}/revdeck --version").strip
  end
end
