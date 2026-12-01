package model

import "testing"

func TestCourseDeliveryModeTagMatchesSSOT(t *testing.T) {
	assertSameSet(t, "Course.DeliveryMode", checkTagValues(t, Course{}, "DeliveryMode"), CourseDeliveryModes)
}

func TestCourseDeliveryModesPinned(t *testing.T) {
	assertSameSet(t, "CourseDeliveryModes", CourseDeliveryModes, []string{"self_paced", "cohort"})
}
