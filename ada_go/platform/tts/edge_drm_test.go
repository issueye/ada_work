package tts

import "testing"

func TestSecMSGECTokenMatchesReference(t *testing.T) {
	cases := []struct {
		unix float64
		want string
	}{
		{1700000000.0, "2CD23A2CA0B2595A-F3C846C370E05F9CC83ACC5F995C5F5D87A4D0F14CE8936A0F902E64099E38A2"},
		{1766600000.0, "743FE888C9D541BA-466D490AA2A085C4F3B26916C50D479FE5187E05230529B6CCA5C7F18A06EFF4"},
	}
	for _, tc := range cases {
		if got := secMSGECTokenAt(tc.unix); got != tc.want {
			t.Errorf("unix=%v 令牌不符:\n got=%s\nwant=%s", tc.unix, got, tc.want)
		}
	}
}
