package controller

import (
	"context"
	"fmt"

	appsv1 "k8s.io/api/apps/v1"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/runtime"
	"k8s.io/apimachinery/pkg/util/intstr"
	"k8s.io/utils/ptr"
	ctrl "sigs.k8s.io/controller-runtime"
	"sigs.k8s.io/controller-runtime/pkg/client"
	"sigs.k8s.io/controller-runtime/pkg/controller/controllerutil"
	"sigs.k8s.io/controller-runtime/pkg/log"
	gatewayv1 "sigs.k8s.io/gateway-api/apis/v1"
)

type GatewayReconciler struct {
	client.Client
	Scheme *runtime.Scheme
}

func (r *GatewayReconciler) SetupWithManager(mgr ctrl.Manager) error {
	return ctrl.NewControllerManagedBy(mgr).
		For(&gatewayv1.Gateway{}).
		Complete(r)
}

func (r *GatewayReconciler) Reconcile(ctx context.Context, req ctrl.Request) (ctrl.Result, error) {
	log := log.FromContext(ctx).WithValues("controller", "Gateway")

	var gateway gatewayv1.Gateway
	if err := r.Get(ctx, req.NamespacedName, &gateway); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	var gatewayClass gatewayv1.GatewayClass
	if err := r.Get(ctx, client.ObjectKey{Name: string(gateway.Spec.GatewayClassName)}, &gatewayClass); err != nil {
		return ctrl.Result{}, client.IgnoreNotFound(err)
	}

	if gatewayClass.Spec.ControllerName != controllerName {
		return ctrl.Result{}, nil
	}

	labels := map[string]string{"catflap.io/gateway": gateway.Name}

	configMap := &corev1.ConfigMap{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
			Namespace: gateway.Namespace,
		},
	}
	op, err := controllerutil.CreateOrUpdate(ctx, r.Client, configMap, func() error {
		if configMap.Data == nil {
			configMap.Data = map[string]string{"config.json": "{}"}
		}
		return ctrl.SetControllerReference(&gateway, configMap, r.Scheme)
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	log.Info("reconciled proxy config", "operation", op)

	deployment := &appsv1.Deployment{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
			Namespace: gateway.Namespace,
		},
	}
	op, err = controllerutil.CreateOrUpdate(ctx, r.Client, deployment, func() error {
		deployment.Spec.Replicas = ptr.To(int32(1))
		deployment.Spec.Selector = &metav1.LabelSelector{MatchLabels: labels}
		deployment.Spec.Template = corev1.PodTemplateSpec{
			ObjectMeta: metav1.ObjectMeta{
				Labels: labels,
			},
			Spec: corev1.PodSpec{
				Containers: []corev1.Container{{
					Name:            "proxy",
					Image:           "catflap-proxy:latest",
					ImagePullPolicy: corev1.PullNever,
					Ports: []corev1.ContainerPort{{
						ContainerPort: 8080,
					}},
					VolumeMounts: []corev1.VolumeMount{{
						Name:      "config",
						MountPath: "/etc/catflap",
						ReadOnly:  true,
					}},
				}},
				Volumes: []corev1.Volume{{
					Name: "config",
					VolumeSource: corev1.VolumeSource{
						ConfigMap: &corev1.ConfigMapVolumeSource{
							LocalObjectReference: corev1.LocalObjectReference{
								Name: fmt.Sprintf("catflap-proxy-%s", gateway.Name),
							},
						},
					},
				}},
			},
		}
		return ctrl.SetControllerReference(&gateway, deployment, r.Scheme)
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	log.Info("reconciled proxy deployment", "operation", op)

	service := &corev1.Service{
		ObjectMeta: metav1.ObjectMeta{
			Name:      fmt.Sprintf("catflap-proxy-%s", gateway.Name),
			Namespace: gateway.Namespace,
		},
	}
	op, err = controllerutil.CreateOrUpdate(ctx, r.Client, service, func() error {
		service.Spec.Type = corev1.ServiceTypeLoadBalancer
		service.Spec.Selector = labels
		service.Spec.Ports = nil
		for _, l := range gateway.Spec.Listeners {
			service.Spec.Ports = append(service.Spec.Ports, corev1.ServicePort{
				Name:       string(l.Name),
				Port:       int32(l.Port),
				TargetPort: intstr.FromInt(8080),
				Protocol:   corev1.ProtocolTCP,
			})
		}
		return ctrl.SetControllerReference(&gateway, service, r.Scheme)
	})
	if err != nil {
		return ctrl.Result{}, err
	}
	log.Info("reconciled proxy service", "operation", op)

	return ctrl.Result{}, nil
}
