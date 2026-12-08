package main

import (
	"archive/zip"
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

func slideTestNode(space, local string, attrs map[string]string, children ...*artifactNode) *artifactNode {
	n := &artifactNode{Name: xml.Name{Space: space, Local: local}, Children: children}
	for k, v := range attrs {
		n.Attr = append(n.Attr, xml.Attr{Name: xml.Name{Local: k}, Value: v})
	}
	return n
}

func slideTestSpNode(local string, attrs map[string]string, children ...*artifactNode) *artifactNode {
	return slideTestNode(artifactSlideNS, local, attrs, children...)
}

func drawTestNode(local string, attrs map[string]string, children ...*artifactNode) *artifactNode {
	return slideTestNode(artifactDrawingNS, local, attrs, children...)
}

// bareRect 构造一个 PowerPoint 写出的"空矩形几何"：prstGeom prst="rect" 只挂一个空 avLst。
func bareRect() *artifactNode {
	return drawTestNode("prstGeom", map[string]string{"prst": "rect"}, drawTestNode("avLst", nil))
}

func TestPhase3BareRectangle(t *testing.T) {
	if !phase3BareRectangle(bareRect()) {
		t.Fatal("标准空矩形应被识别")
	}
	withNamespace := bareRect()
	withNamespace.Attr = append([]xml.Attr{{Name: xml.Name{Local: "xmlns"}, Value: artifactDrawingNS}}, withNamespace.Attr...)
	if !phase3BareRectangle(withNamespace) {
		t.Fatal("xmlns 声明不应影响识别")
	}
	cases := map[string]*artifactNode{
		"nil":            nil,
		"slide 命名空间":     slideTestSpNode("prstGeom", map[string]string{"prst": "rect"}, drawTestNode("avLst", nil)),
		"非 prstGeom":     drawTestNode("custGeom", map[string]string{"prst": "rect"}, drawTestNode("avLst", nil)),
		"非矩形":            drawTestNode("prstGeom", map[string]string{"prst": "ellipse"}, drawTestNode("avLst", nil)),
		"带文本":            {Name: xml.Name{Space: artifactDrawingNS, Local: "prstGeom"}, Text: "x"},
		"无子节点":           drawTestNode("prstGeom", map[string]string{"prst": "rect"}),
		"多个子节点":          drawTestNode("prstGeom", map[string]string{"prst": "rect"}, drawTestNode("avLst", nil), drawTestNode("avLst", nil)),
		"多余属性":           drawTestNode("prstGeom", map[string]string{"prst": "rect", "fLocksRectAccess": "1"}, drawTestNode("avLst", nil)),
		"子节点不是 avLst":    drawTestNode("prstGeom", map[string]string{"prst": "rect"}, drawTestNode("gd", nil)),
		"avLst 非空":       drawTestNode("prstGeom", map[string]string{"prst": "rect"}, drawTestNode("avLst", map[string]string{"g": "1"})),
		"avLst 属于命名空间前缀": drawTestNode("prstGeom", map[string]string{"prst": "rect"}, slideTestNode(artifactSlideNS, "avLst", nil)),
	}
	for name, node := range cases {
		if phase3BareRectangle(node) {
			t.Fatalf("%s 不该被当作空矩形", name)
		}
	}
}

func TestPhase3RemoveInheritedRectangle(t *testing.T) {
	rect := bareRect()
	shape := slideTestSpNode("sp", nil,
		slideTestSpNode("nvSpPr", nil, slideTestSpNode("cNvPr", map[string]string{"name": "矩形 1"})),
		slideTestSpNode("spPr", nil, rect, drawTestNode("solidFill", nil)),
		slideTestSpNode("txBody", nil),
	)
	out := phase3RemoveInheritedRectangle(shape)
	props := phase3SlideChild(out, artifactSlideNS, "spPr")
	if props == nil || len(props.Children) != 1 || props.Children[0].Name.Local != "solidFill" {
		t.Fatalf("只应移除继承矩形，实际子节点 %+v", props)
	}
	if original := phase3SlideChild(shape, artifactSlideNS, "spPr"); len(original.Children) != 2 {
		t.Fatal("原节点不应被就地修改")
	}
	if len(out.Children) != 3 || out.Children[0] != shape.Children[0] {
		t.Fatal("非 spPr 子节点应原样保留")
	}
	plain := slideTestSpNode("sp", nil, slideTestSpNode("txBody", nil))
	kept := phase3RemoveInheritedRectangle(plain)
	if len(kept.Children) != 1 || kept.Children[0].Name.Local != "txBody" {
		t.Fatalf("没有 spPr 的形状应保持不变：%+v", kept)
	}
}

func TestPhase3SolidLineDash(t *testing.T) {
	if !phase3SolidLineDash(drawTestNode("prstDash", map[string]string{"val": "solid"})) {
		t.Fatal("实线应被识别")
	}
	cases := map[string]*artifactNode{
		"nil":        nil,
		"命名空间":       slideTestSpNode("prstDash", map[string]string{"val": "solid"}),
		"非 prstDash": drawTestNode("solidFill", map[string]string{"val": "solid"}),
		"无属性":        drawTestNode("prstDash", nil),
		"多个属性":       drawTestNode("prstDash", map[string]string{"val": "solid", "cap": "flat"}),
		"带子节点":       drawTestNode("prstDash", map[string]string{"val": "solid"}, drawTestNode("avLst", nil)),
		"虚线":         drawTestNode("prstDash", map[string]string{"val": "dash"}),
	}
	for name, node := range cases {
		if phase3SolidLineDash(node) {
			t.Fatalf("%s 不该被当作实线", name)
		}
	}
	cases["带文本"] = &artifactNode{Name: xml.Name{Space: artifactDrawingNS, Local: "prstDash"}, Text: "x", Attr: []xml.Attr{{Name: xml.Name{Local: "val"}, Value: "solid"}}}
	if phase3SolidLineDash(cases["带文本"]) {
		t.Fatal("带文本的节点不该被当作实线")
	}
}

func TestPhase3RemoveInheritedLineDefaults(t *testing.T) {
	shape := slideTestSpNode("sp", nil,
		slideTestSpNode("spPr", nil,
			drawTestNode("ln", map[string]string{"cap": "flat", "cmpd": "sng", "algn": "ctr", "w": "12700"},
				drawTestNode("prstDash", map[string]string{"val": "solid"}),
				drawTestNode("solidFill", nil),
			),
		),
	)
	inherited := drawTestNode("ln", map[string]string{"cap": "flat", "w": "6350"}, drawTestNode("prstDash", map[string]string{"val": "solid"}))
	out := phase3RemoveInheritedLineDefaults(shape, inherited)
	line := phase3SlideChild(phase3SlideChild(out, artifactSlideNS, "spPr"), artifactDrawingNS, "ln")
	if line == nil {
		t.Fatal("线条节点丢失")
	}
	if got := line.attr("cap"); got != "" {
		t.Fatalf("与继承一致的默认值应删除，cap=%q", got)
	}
	if got := line.attr("w"); got != "12700" {
		t.Fatalf("显式线宽应保留，w=%q", got)
	}
	if got := line.attr("cmpd"); got != "sng" {
		t.Fatalf("继承侧没有的证据不能当默认值删除，cmpd=%q", got)
	}
	if len(line.Children) != 1 || line.Children[0].Name.Local != "solidFill" {
		t.Fatalf("与继承一致的实线样式应删除：%+v", line.Children)
	}
	original := phase3SlideChild(phase3SlideChild(shape, artifactSlideNS, "spPr"), artifactDrawingNS, "ln")
	if len(original.Attr) != 4 || len(original.Children) != 2 {
		t.Fatal("原节点不应被就地修改")
	}
	if got := phase3RemoveInheritedLineDefaults(shape, nil); got != shape {
		t.Fatal("没有继承证据时应原样返回")
	}
	noProps := slideTestSpNode("sp", nil, slideTestSpNode("txBody", nil))
	if got := phase3RemoveInheritedLineDefaults(noProps, inherited); len(got.Children) != 1 {
		t.Fatalf("没有 spPr 的形状应保持不变：%+v", got)
	}
	dashed := slideTestSpNode("sp", nil,
		slideTestSpNode("spPr", nil,
			drawTestNode("ln", nil, drawTestNode("prstDash", map[string]string{"val": "dash"})),
		),
	)
	kept := phase3RemoveInheritedLineDefaults(dashed, drawTestNode("ln", nil, drawTestNode("prstDash", map[string]string{"val": "solid"})))
	keptLine := phase3SlideChild(phase3SlideChild(kept, artifactSlideNS, "spPr"), artifactDrawingNS, "ln")
	if len(keptLine.Children) != 1 || keptLine.Children[0].attr("val") != "dash" {
		t.Fatalf("与继承不同的线型应保留：%+v", keptLine.Children)
	}
}

func TestPhase3SlideEditedShapeMatching(t *testing.T) {
	textRun := slideTestSpNode("txBody", nil, drawTestNode("p", nil,
		&artifactNode{Name: xml.Name{Space: artifactDrawingNS, Local: "t"}, Text: "季度总结"},
	))
	shape := slideTestSpNode("sp", nil,
		slideTestSpNode("nvSpPr", nil, slideTestSpNode("cNvPr", map[string]string{"name": "标题 1"})),
		textRun,
	)
	if phase3SlideEditedShape(shape, phase3SlidesSpec{Format: &phase3SlideFormatSpec{Text: "季度总结"}}) != true {
		t.Fatal("文字匹配时应命中")
	}
	if phase3SlideEditedShape(shape, phase3SlidesSpec{Format: &phase3SlideFormatSpec{Text: "别的文字"}}) {
		t.Fatal("文字不匹配时不该命中")
	}
	if !phase3SlideEditedShape(shape, phase3SlidesSpec{Shape: &phase3SlideShapeSpec{Name: "标题 1"}}) {
		t.Fatal("形状名匹配时应命中")
	}
	if phase3SlideEditedShape(shape, phase3SlidesSpec{Shape: &phase3SlideShapeSpec{Name: "标题 2"}}) {
		t.Fatal("形状名不匹配时不该命中")
	}
	if !phase3SlideEditedShape(shape, phase3SlidesSpec{Placeholder: &phase3SlidePlaceholderSpec{Name: "标题 1"}}) {
		t.Fatal("占位符名匹配时应命中")
	}
	if phase3SlideEditedShape(shape, phase3SlidesSpec{Placeholder: &phase3SlidePlaceholderSpec{Name: "标题 9"}}) {
		t.Fatal("占位符名不匹配时不该命中")
	}
	if phase3SlideEditedShape(shape, phase3SlidesSpec{}) {
		t.Fatal("没有编辑意图时不该命中")
	}
	if phase3SlideEditedShape(slideTestSpNode("pic", nil), phase3SlidesSpec{Format: &phase3SlideFormatSpec{Text: ""}}) {
		t.Fatal("非 sp 节点不该命中")
	}
}

func TestPhase3SlideEditedDefaultsFilterRequiresPresentation(t *testing.T) {
	inner := func(_ int, n *artifactNode) (*artifactNode, error) { return n, nil }
	missing := filepath.Join(t.TempDir(), "missing.pptx")
	if _, err := phase3SlideEditedDefaultsFilter(missing, []string{"1"}, phase3SlidesSpec{SlideID: "1"}, inner); err == nil {
		t.Fatal("不存在的文件应失败")
	}
	empty := filepath.Join(t.TempDir(), "empty.pptx")
	f, err := os.Create(empty)
	if err != nil {
		t.Fatal(err)
	}
	zw := zip.NewWriter(f)
	part, err := zw.Create("docProps/app.xml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte("<Properties/>")); err != nil {
		t.Fatal(err)
	}
	if err = zw.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	if _, err = phase3SlideEditedDefaultsFilter(empty, []string{"1"}, phase3SlidesSpec{SlideID: "1"}, inner); err == nil {
		t.Fatal("缺少 presentation.xml 的包应失败")
	}
}
