package ipam

import (
	"context"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/siderolabs/talos-cloud-controller-manager/pkg/nodeipam/ipam/cidrset"

	v1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/client-go/kubernetes/fake"
	corelisters "k8s.io/client-go/listers/core/v1"
	"k8s.io/client-go/tools/cache"
	fcache "k8s.io/client-go/tools/cache/testing"
)

type testAllocator struct {
	cidrSet *cidrset.CidrSet
	length  func() int
	next    func() any
}

type testNodeInformer struct {
	informer cache.SharedIndexInformer
}

func (i testNodeInformer) Informer() cache.SharedIndexInformer {
	return i.informer
}

func (i testNodeInformer) Lister() corelisters.NodeLister {
	return corelisters.NewNodeLister(i.informer.GetIndexer())
}

func TestNodeDeleteFromRelist(t *testing.T) {
	_, clusterCIDR, err := net.ParseCIDR("10.244.0.0/23")
	require.NoError(t, err)

	params := CIDRAllocatorParams{
		ClusterCIDRs:      []*net.IPNet{clusterCIDR},
		NodeCIDRMaskSizes: []int{24},
	}

	for _, tt := range []struct {
		name     string
		allocate func(context.Context, *fake.Clientset, testNodeInformer, *v1.NodeList) (testAllocator, error)
	}{
		{
			name: "range allocator",
			allocate: func(ctx context.Context, client *fake.Clientset, nodeInformer testNodeInformer, nodeList *v1.NodeList) (testAllocator, error) {
				allocator, err := NewCIDRRangeAllocator(ctx, client, nodeInformer, params, nodeList)
				if err != nil {
					return testAllocator{}, err
				}

				ra := allocator.(*rangeAllocator)
				queue := ra.queue

				return testAllocator{
					cidrSet: ra.cidrSets[0],
					length:  queue.Len,
					next: func() any {
						key, _ := queue.Get()
						queue.Done(key)
						queue.Forget(key)

						return key
					},
				}, nil
			},
		},
		{
			name: "cloud allocator",
			allocate: func(ctx context.Context, client *fake.Clientset, nodeInformer testNodeInformer, nodeList *v1.NodeList) (testAllocator, error) {
				allocator, err := NewCIDRCloudAllocator(ctx, client, nodeInformer, params, nodeList)
				if err != nil {
					return testAllocator{}, err
				}

				ra := allocator.(*cloudAllocator)
				queue := ra.queue

				return testAllocator{
					cidrSet: ra.cidrSets[netip.MustParsePrefix(clusterCIDR.String())],
					length:  queue.Len,
					next: func() any {
						key, _ := queue.Get()
						queue.Done(key)
						queue.Forget(key)

						return key
					},
				}, nil
			},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()

			node := &v1.Node{
				ObjectMeta: metav1.ObjectMeta{Name: "node0"},
				Spec: v1.NodeSpec{
					PodCIDR:  "10.244.1.0/24",
					PodCIDRs: []string{"10.244.1.0/24"},
				},
			}

			source := fcache.NewFakeControllerSource()
			source.Add(node)

			nodeInformer := testNodeInformer{
				informer: cache.NewSharedIndexInformer(source, &v1.Node{}, 0, cache.Indexers{}),
			}

			allocator, err := tt.allocate(ctx, fake.NewClientset(node), nodeInformer, &v1.NodeList{Items: []v1.Node{*node}})
			require.NoError(t, err)

			go nodeInformer.informer.Run(ctx.Done())

			require.True(t, cache.WaitForCacheSync(ctx.Done(), nodeInformer.informer.HasSynced))

			require.Equal(t, "node0", allocator.next())

			// The cluster CIDR holds two node CIDRs. Take the free one, so that only
			// the CIDR of node0 can be allocated after the delete.
			podCIDR, err := allocator.cidrSet.AllocateNext()
			require.NoError(t, err)
			require.Equal(t, "10.244.0.0/24", podCIDR.String())

			_, err = allocator.cidrSet.AllocateNext()
			require.ErrorIs(t, err, cidrset.ErrCIDRRangeNoCIDRsRemaining)

			// The watch misses the delete, so the informer sees it on the relist
			// and passes a cache.DeletedFinalStateUnknown to DeleteFunc.
			source.DeleteDropWatch(node)
			source.ResetWatch()

			require.Eventually(t, func() bool { return allocator.length() == 1 }, 5*time.Second, 10*time.Millisecond)
			require.Equal(t, "node0", allocator.next())

			podCIDR, err = allocator.cidrSet.AllocateNext()
			require.NoError(t, err, "CIDR of the deleted node was not released")
			require.Equal(t, "10.244.1.0/24", podCIDR.String())
		})
	}
}
