class Revdeck < Formula
  desc "Read-only live board for open Forgejo and GitHub pull requests"
  homepage "https://github.com/flubbes/revdeck"
  url "https://github.com/flubbes/revdeck.git",
      tag: "v0.3.4" # x-release-please-version
  license "MIT"

  on_macos do
    depends_on macos: :sequoia
  end

  # Installs the tested archive of the release, because Blood cannot build on every supported computer.
  # Its checksum cannot be written here: the archive is built from the same commit as this file.
  def install
    arch = Hardware::CPU.arm? ? "arm64" : "amd64"
    archive = "revdeck_#{version}_#{OS.mac? ? "darwin" : "linux"}_#{arch}.tar.gz"
    [archive, "checksums.txt"].each do |file|
      system "curl", "-fsSL", "--retry", "3", "-O", "https://github.com/flubbes/revdeck/releases/download/v#{version}/#{file}"
    end
    expected = File.foreach("checksums.txt").map(&:split).find { |_, name| name == archive }&.first
    odie "#{archive} does not match its checksum" if expected != Digest::SHA256.file(archive).hexdigest

    system "tar", "-xzf", archive, "revdeck", "THIRD_PARTY_NOTICES"
    bin.install "revdeck"
    prefix.install "THIRD_PARTY_NOTICES"
  end

  test do
    assert_equal "revdeck #{version}", shell_output("#{bin}/revdeck --version").strip
  end
end
