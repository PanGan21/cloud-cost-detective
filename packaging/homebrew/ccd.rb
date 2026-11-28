# The release workflow replaces the @...@ values and pushes this formula to PanGan21/homebrew-tap.
class Ccd < Formula
  desc "Local, read-only tool that explains your cloud bill"
  homepage "https://github.com/PanGan21/cloud-cost-detective"
  license "MIT"

  on_macos do
    on_arm do
      url "https://github.com/PanGan21/cloud-cost-detective/releases/download/v@VERSION@/ccd_darwin_arm64.tar.gz"
      sha256 "@SHA256_DARWIN_ARM64@"
    end
    on_intel do
      url "https://github.com/PanGan21/cloud-cost-detective/releases/download/v@VERSION@/ccd_darwin_amd64.tar.gz"
      sha256 "@SHA256_DARWIN_AMD64@"
    end
  end

  on_linux do
    on_arm do
      url "https://github.com/PanGan21/cloud-cost-detective/releases/download/v@VERSION@/ccd_linux_arm64.tar.gz"
      sha256 "@SHA256_LINUX_ARM64@"
    end
    on_intel do
      url "https://github.com/PanGan21/cloud-cost-detective/releases/download/v@VERSION@/ccd_linux_amd64.tar.gz"
      sha256 "@SHA256_LINUX_AMD64@"
    end
  end

  def install
    bin.install "ccd"
  end

  test do
    assert_match version.to_s, shell_output("#{bin}/ccd --version")
  end
end
