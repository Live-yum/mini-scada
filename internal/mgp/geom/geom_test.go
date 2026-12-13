package geom

import "testing"

func TestColorDecode(t *testing.T) {
	color, err := Color([]byte{1, 2, 3, 255})
	if err != nil || color != [4]int{3, 2, 1, 255} {
		t.Fatalf("Color = %v %v", color, err)
	}
	color, err = Color([]byte{1, 2, 3, 0})
	if err != nil || color != [4]int{1, 2, 3, 255} {
		t.Fatalf("Color(alpha=0) = %v %v", color, err)
	}
}

func TestCurvedPointsStraight(t *testing.T) {
	points, err := CurvedPoints([]float64{0, 0, 10, 0}, 0.5, false)
	if err != nil || len(points) != 2 {
		t.Fatalf("CurvedPoints = %v %v", points, err)
	}
	if points[0] != [2]float64{0, 0} || points[1] != [2]float64{10, 0} {
		t.Fatalf("points = %v", points)
	}
}
