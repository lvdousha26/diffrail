package paper

import (
	"strings"
	"testing"
)

func TestDetectPaper(t *testing.T) {
	for _, tt := range []struct {
		name string
		text string
		want bool
	}{
		{"study", "1 Introduction\n2 Methods\n3 Results\n4 Limitations\n5 Conclusion", true},
		{"markdown", "## 一、引言\n## 二、研究方法\n## 三、实验结果\n## 四、局限性\n## 五、结论", true},
		{"inline abstract", "Abstract—We vary the decoder.\nII. Methodology\nIII. Experimental Results", true},
		{"Chinese paragraph", "摘要：我们提出一种新方法。\n研究方法\n实验设置", true},
		{"PDF spacing", "摘 要\n1 引 言\n文 献 综 述\n参　考　文　献", true},
		{"survey", "Abstract\nLiterature Review\nReferences", true},
		{"Chinese survey", "【摘要】文献回顾。\n文献综述\n参考文献", true},
		{"numbered citations", "Abstract\nIntroduction\nSee prior work [4, 7–9].", true},
		{"author and year", "Abstract\nIntroduction\nSmith et al. (2024) report gains.", true},
		{"LaTeX", `\begin{abstract}
\end{abstract}
\section{Introduction}
See \citep{study}.`, true},
		{"bibliography", `\begin{abstract}
\section*{Related Work}
\bibliography{articles}`, true},
		{"empty", "", false},
		{"ordinary text", "The abstract mentions methods and experiments.\nStudy\nFindings\nEvidence 1", false},
		{"README", "# Tool\n## Introduction\n## Architecture\n## Implementation\n## Benchmarks\n## Limitations\n## References", false},
		{"README links", "# Tool\n## Introduction\nInstall via npm.\n## References\n[1]: https://example.org/docs", false},
		{"weekly report", "摘要\n引言\n本周业绩增长。\n结论", false},
		{"isolated terms", "Results\nResults\nResults\nExperiments\nMethods", false},
		{"citation list", "References\n[1] Author, year.\n[2] Author, year.", false},
		{"LaTeX comment", "% \\begin{abstract}\nMethods\nResults\n% \\bibliography{articles}", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var d Detector
			for line := range strings.SplitSeq(tt.text, "\n") {
				d.Observe(line)
			}
			if got := d.IsPaper(); got != tt.want {
				t.Errorf("IsPaper() = %t, want %t", got, tt.want)
			}
		})
	}
}

func TestDetectBounded(t *testing.T) {
	var d Detector
	for range maxSections {
		d.Observe("ordinary prose")
	}
	for _, text := range []string{"Abstract", "Methods", "Results"} {
		d.Observe(text)
	}
	if d.IsPaper() {
		t.Fatal("detector processed content past its limit")
	}
}
