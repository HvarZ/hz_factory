class Hz < Formula
  desc "Coordinate code reviews across local coding agents"
  homepage "https://github.com/HvarZ/hz_factory"
  url "https://github.com/HvarZ/hz_factory.git", tag: "v0.2.0"
  version "0.2.0"
  license "0BSD"

  depends_on "go" => :build

  def install
    system "go", "build", *std_go_args, "./cmd/hz"
    system "bash", "scripts/notices.sh", pkgshare/"licenses"
  end

  test do
    assert_equal "hz v#{version}", shell_output("#{bin}/hz version").strip
    ENV["CODEX_HOME"] = testpath/".codex"
    system bin/"hz", "init", "--skill-only", "--writer", "codex"
    assert_path_exists testpath/".codex/skills/hz/SKILL.md"
  end
end
